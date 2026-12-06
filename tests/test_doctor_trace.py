"""doctor.sh fails on antler configuration committed to a trace: none clone.

A trace: none organisation's repositories carry no trace of this toolchain, so
a committed marker, a committed .antler/ directory, or a committed
.claude/settings.json enabling one of our plugins there is the leak the trace
rule exists for -- it names the toolchain, or the organisation, on a shared
server. Under trace: tracked each is allowed, and a committed plugin entry
counts as enabled.

Only the named section's lines are asserted, as in test_doctor_org_skills.
"""
import json
import os
import unittest

from installer_sandbox import ORG, ORG_PLUGIN_DIR, Sandbox

PLUGIN = ORG_PLUGIN_DIR + "@antler"
CLEAN = "no clone of a trace: none project carries antler configuration"


def section(out, title):
    lines = out.splitlines()
    start = lines.index(title)
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def project(trace=None, roots=("~/work/a",)):
    p = {"name": "p", "organisation": ORG, "roots": list(roots)}
    if trace is not None:
        p["trace"] = trace
    return [p]


def write(root, rel, body):
    path = os.path.join(root, rel)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(body)


def committed_settings(sb, root, enabled=None):
    write(root, ".claude/settings.json",
          json.dumps({"enabledPlugins": enabled if enabled is not None else {PLUGIN: True}}))
    sb.commit(root, ".claude/settings.json")


class DoctorChecksEachClonesTrace(unittest.TestCase):
    def doctor(self, sb):
        return sb.run("doctor.sh", "--offline")

    def test_a_committed_marker_in_a_none_clone_fails(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            write(root, ".antler.json", '{"project": "p"}\n')
            sb.commit(root, ".antler.json")
            r = self.doctor(sb)
            out = section(r.stdout, "Trace")
            self.assertIn("FAIL", out)
            self.assertIn(".antler.json is committed in %s, whose project is trace: none" % root, out)
            self.assertIn("git rm --cached .antler.json && commit", out)
            self.assertNotIn(CLEAN, out)
            self.assertEqual(r.returncode, 1)

    def test_a_committed_antler_directory_in_a_none_clone_fails(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            write(root, ".antler/project.json", "{}\n")
            sb.commit(root, ".antler/project.json")
            r = self.doctor(sb)
            out = section(r.stdout, "Trace")
            self.assertIn("FAIL", out)
            self.assertIn(".antler/project.json is committed in " + root, out)
            self.assertEqual(r.returncode, 1)

    def test_a_marker_committed_under_another_case_still_fails(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            write(root, ".ANTLER.json", '{"project": "p"}\n')
            sb.commit(root, ".ANTLER.json")
            r = self.doctor(sb)
            out = section(r.stdout, "Trace")
            self.assertIn(".ANTLER.json is committed in " + root, out)
            self.assertEqual(r.returncode, 1)

    def test_an_undeclared_trace_is_none(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project(None))
            write(root, ".antler.json", '{"project": "p"}\n')
            sb.commit(root, ".antler.json")
            r = self.doctor(sb)
            self.assertIn("FAIL", section(r.stdout, "Trace"))
            self.assertEqual(r.returncode, 1)

    def test_a_committed_marker_in_a_tracked_clone_is_fine(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("tracked"))
            write(root, ".antler.json", '{"project": "p"}\n')
            write(root, ".antler/project.json", "{}\n")
            sb.commit(root, ".antler.json", ".antler/project.json")
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertNotIn("FAIL", out)
            self.assertIn(CLEAN, out)

    def test_an_untracked_marker_is_fine(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            write(root, ".antler.json", '{"project": "p"}\n')
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertNotIn("FAIL", out)
            self.assertIn(CLEAN, out)

    def test_committed_claude_settings_enabling_our_plugin_fails_under_none(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            committed_settings(sb, root)
            r = self.doctor(sb)
            out = section(r.stdout, "Trace")
            self.assertIn("FAIL", out)
            self.assertIn("%s/.claude/settings.json is committed and enables %s, whose project is trace: none"
                          % (root, PLUGIN), out)
            self.assertIn("remove it there and enable it at local scope: ./install.sh", out)
            self.assertEqual(r.returncode, 1)

    def test_committed_claude_settings_enabling_a_pack_project_plugin_fails_under_none(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            d = sb.add_pack_plugin("house", "project-p")
            sb.set_packs([{"name": "house", "dir": d, "marketplace": "house",
                           "plugins": ["project-p"]}])
            committed_settings(sb, root, {"project-p@house": True})
            r = self.doctor(sb)
            self.assertIn("enables project-p@house", section(r.stdout, "Trace"))
            self.assertEqual(r.returncode, 1)

    def test_committed_claude_settings_enabling_someone_elses_plugin_is_fine(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            committed_settings(sb, root, {"org-acme@elsewhere": True, PLUGIN: False})
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertNotIn("FAIL", out)
            self.assertIn(CLEAN, out)

    def test_committed_claude_settings_enabling_our_plugin_counts_as_enabled_under_tracked(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("tracked"))
            committed_settings(sb, root)
            r = self.doctor(sb)
            skills = section(r.stdout, "Organisation skills")
            self.assertIn("ok    %s in %s  (committed in .claude/settings.json)" % (PLUGIN, root), skills)
            self.assertNotIn("is not enabled", skills)
            self.assertNotIn("FAIL", section(r.stdout, "Trace"))

    def test_uncommitted_claude_settings_do_not_count_as_enabled_under_tracked(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("tracked"))
            write(root, ".claude/settings.json", json.dumps({"enabledPlugins": {PLUGIN: True}}))
            skills = section(self.doctor(sb).stdout, "Organisation skills")
            self.assertIn("is not enabled", skills)

    def test_a_pinned_clones_trace_is_read_from_markers(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            write(root, ".antler.json", '{"for": "org:%s"}\n' % ORG)
            sb.commit(root, ".antler.json")
            marker = {"dir": root, "file": os.path.join(root, ".antler.json"), "for": "org:" + ORG,
                      "project": "", "organisation": ORG}
            sb.set_markers([dict(marker, trace="tracked")])
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertNotIn("FAIL", out)
            sb.set_markers([dict(marker, trace="none")])
            r = self.doctor(sb)
            self.assertIn(".antler.json is committed in " + root, section(r.stdout, "Trace"))
            self.assertEqual(r.returncode, 1)

    def test_a_worktree_root_is_checked_at_its_main_checkout(self):
        with Sandbox(real_doctor=True) as sb:
            main = sb.add_root("work/main")
            write(main, ".antler.json", '{"project": "p"}\n')
            sb.commit(main, ".antler.json")
            sb.add_worktree(main, "work/wt")
            sb.set_projects(project("none", roots=("~/work/wt",)))
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertEqual(out.count(".antler.json is committed in " + main + ","), 1, out)

    def test_a_clone_named_none_anywhere_is_judged_none(self):
        # The strictest trace wins: a clone that is a tracked project's root and
        # also pinned to a none organisation is none.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            write(root, ".antler.json", '{"project": "p"}\n')
            sb.commit(root, ".antler.json")
            sb.set_projects(project("tracked"))
            sb.set_markers([{"dir": root, "file": os.path.join(root, ".antler.json"),
                             "for": "org:other", "project": "", "organisation": "other",
                             "trace": "none"}])
            self.assertIn("FAIL", section(self.doctor(sb).stdout, "Trace"))

    def test_a_control_character_in_a_committed_name_cannot_forge_a_line(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            name = ".antler/x\n  ok    forged"
            write(root, name, "{}\n")
            sb.commit(root, name)
            out = section(self.doctor(sb).stdout, "Trace")
            self.assertNotIn("\n  ok    forged", out)
            self.assertIn("FAIL", out)

    def test_committed_local_settings_enabling_our_plugin_fail_under_none(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            write(root, ".claude/settings.local.json", json.dumps({"enabledPlugins": {PLUGIN: True}}))
            sb.commit(root, ".claude/settings.local.json")
            r = self.doctor(sb)
            self.assertIn("%s/.claude/settings.local.json is committed and enables %s, whose project is trace: none"
                          % (root, PLUGIN), section(r.stdout, "Trace"))
            self.assertEqual(r.returncode, 1)

    def test_a_malformed_committed_settings_file_does_not_stop_the_clones_after_it(self):
        with Sandbox(real_doctor=True) as sb:
            bad = sb.add_root("work/a")
            good = sb.add_root("work/b")
            sb.set_projects(project("tracked", roots=("~/work/a", "~/work/b")))
            write(bad, ".claude/settings.json", json.dumps({"enabledPlugins": ["x"]}))
            sb.commit(bad, ".claude/settings.json")
            skills = section(self.doctor(sb).stdout, "Organisation skills")
            self.assertIn("is not enabled in " + bad, skills)
            self.assertIn("is not enabled in " + good, skills)

    def test_an_exported_git_dir_does_not_redirect_a_clone(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            decoy = sb.add_root("work/decoy")
            sb.set_projects(project("none"))
            write(root, ".antler.json", '{"project": "p"}\n')
            sb.commit(root, ".antler.json")
            # Read through the decoy, the clone would look enabled.
            write(decoy, ".claude/settings.local.json", json.dumps({"enabledPlugins": {PLUGIN: True}}))
            sb.extra_env["GIT_DIR"] = os.path.join(decoy, ".git")
            r = self.doctor(sb)
            out = section(r.stdout, "Trace")
            self.assertIn(".antler.json is committed in %s," % root, out)
            self.assertIn("is not enabled in " + root, section(r.stdout, "Organisation skills"))

    def test_a_root_with_a_control_character_or_a_bar_is_reported_not_skipped_silently(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_root("work/a|b")
            sb.add_root("work/c\nd")
            sb.set_projects(project("none", roots=("~/work/a|b", "~/work/c\nd")))
            skills = section(self.doctor(sb).stdout, "Organisation skills")
            self.assertIn("warn  %s/work/a\ufffdb is a project root or pinned clone whose path holds" % sb.home,
                          skills)
            self.assertIn("%s/work/c\ufffdd is a project root" % sb.home, skills)
            self.assertNotIn("\nd is a project root", skills)

    def test_a_settings_file_that_is_a_link_or_oversize_is_not_read(self):
        # Final review, finding 4, as in test_install_trace.
        for kind in ("link", "oversize"):
            with self.subTest(kind=kind), Sandbox(real_doctor=True) as sb:
                root = sb.add_root("work/a")
                sb.set_projects(project("tracked"))
                body = {"enabledPlugins": {PLUGIN: True}}
                path = os.path.join(root, ".claude", "settings.json")
                os.makedirs(os.path.dirname(path))
                if kind == "link":
                    target = os.path.join(sb.home, "elsewhere.json")
                    with open(target, "w") as f:
                        json.dump(body, f)
                    os.symlink(target, path)
                else:
                    body["pad"] = "x" * (2 << 20)
                    with open(path, "w") as f:
                        json.dump(body, f)
                sb.commit(root, ".claude/settings.json")
                skills = section(self.doctor(sb).stdout, "Organisation skills")
                self.assertIn("is not enabled in " + root, skills)

    def test_a_settings_file_linked_to_a_device_or_a_fifo_does_not_hang(self):
        for kind in ("dev-zero", "fifo"):
            with self.subTest(kind=kind), Sandbox(real_doctor=True) as sb:
                root = sb.add_root("work/a")
                sb.set_projects(project("tracked"))
                os.makedirs(os.path.join(root, ".claude"))
                for name in ("settings.json", "settings.local.json"):
                    path = os.path.join(root, ".claude", name)
                    if kind == "fifo":
                        os.mkfifo(path)
                    else:
                        os.symlink("/dev/zero", path)
                if kind == "dev-zero":
                    sb.commit(root, ".claude/settings.json")
                skills = section(self.doctor(sb).stdout, "Organisation skills")
                self.assertIn("is not enabled in " + root, skills)

    def test_nothing_to_check_is_ok(self):
        with Sandbox(real_doctor=True) as sb:
            self.assertIn(CLEAN, section(self.doctor(sb).stdout, "Trace"))


if __name__ == "__main__":
    unittest.main()
