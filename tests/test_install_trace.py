"""install.sh honours each clone's trace.

Under trace: tracked a clone's committed .claude/settings.json may enable its
organisation plugin, and that counts as enabled -- so nothing is enabled again
at local scope. Under trace: none the committed entry is a leak doctor.sh
fails on; install.sh still enables the plugin locally, and never edits the
tracked file, whatever the trace.
"""
import json
import os
import unittest

from installer_sandbox import ORG, ORG_PLUGIN_DIR, Sandbox

PLUGIN = ORG_PLUGIN_DIR + "@antler"


def project(trace):
    return [{"name": "p", "organisation": ORG, "roots": ["~/work/a"], "trace": trace}]


def commit_settings(sb, root):
    path = os.path.join(root, ".claude", "settings.json")
    os.makedirs(os.path.dirname(path))
    with open(path, "w") as f:
        json.dump({"enabledPlugins": {PLUGIN: True}}, f)
    sb.commit(root, ".claude/settings.json")
    with open(path, "rb") as f:
        return path, f.read()


def local_installs(sb, root):
    return [argv for cwd, argv in sb.calls()
            if cwd == os.path.realpath(root) and argv[:2] == ["plugin", "install"]
            and "--scope" in argv and argv[argv.index("--scope") + 1] == "local"]


class InstallHonoursTrace(unittest.TestCase):
    def test_a_tracked_clone_with_the_plugin_committed_is_not_enabled_again_locally(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("tracked"))
            path, before = commit_settings(sb, root)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(local_installs(sb, root), [])
            self.assertIn("committed in .claude/settings.json", r.stdout)
            with open(path, "rb") as f:
                self.assertEqual(f.read(), before)

    def test_a_none_clone_with_the_plugin_committed_is_still_enabled_locally_and_the_file_is_not_touched(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("none"))
            path, before = commit_settings(sb, root)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(local_installs(sb, root), [["plugin", "install", PLUGIN, "--scope", "local"]])
            with open(path, "rb") as f:
                self.assertEqual(f.read(), before)

    def test_an_undeclared_trace_is_none(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects([{"name": "p", "organisation": ORG, "roots": ["~/work/a"]}])
            commit_settings(sb, root)
            sb.run("install.sh")
            self.assertEqual(local_installs(sb, root), [["plugin", "install", PLUGIN, "--scope", "local"]])

    def test_uninstall_leaves_a_committed_entry_alone(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(project("tracked"))
            path, before = commit_settings(sb, root)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn("uninstall", [a[1] for _, a in sb.calls() if len(a) > 1])
            with open(path, "rb") as f:
                self.assertEqual(f.read(), before)

    def test_a_root_with_a_control_character_is_not_acted_on(self):
        with Sandbox() as sb:
            sb.add_root("work/a\nb")
            sb.set_projects([{"name": "p", "organisation": ORG, "roots": ["~/work/a\nb"]}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]], [])

    def test_a_malformed_committed_settings_file_does_not_stop_the_clones_after_it(self):
        # enabledPlugins as a list used to raise inside org_roots, which
        # install.sh swallows -- every later clone got no line and was never enabled.
        with Sandbox() as sb:
            bad = sb.add_root("work/a")
            good = sb.add_root("work/b")
            sb.set_projects([{"name": "p", "organisation": ORG, "roots": ["~/work/a", "~/work/b"],
                              "trace": "tracked"}])
            os.makedirs(os.path.join(bad, ".claude"))
            with open(os.path.join(bad, ".claude", "settings.json"), "w") as f:
                json.dump({"enabledPlugins": ["x"]}, f)
            sb.commit(bad, ".claude/settings.json")
            os.makedirs(os.path.join(good, ".claude"))
            with open(os.path.join(good, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": "x"}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(local_installs(sb, bad), [["plugin", "install", PLUGIN, "--scope", "local"]])
            self.assertEqual(local_installs(sb, good), [["plugin", "install", PLUGIN, "--scope", "local"]])

    def test_an_exported_git_dir_does_not_redirect_a_clone(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            decoy = sb.add_root("work/decoy")
            sb.set_projects(project("none"))
            sb.extra_env["GIT_DIR"] = os.path.join(decoy, ".git")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(local_installs(sb, root), [["plugin", "install", PLUGIN, "--scope", "local"]])
            self.assertEqual(local_installs(sb, decoy), [])

    def test_a_settings_file_that_is_a_link_or_oversize_is_not_read(self):
        # Final review, finding 4: git commits a symbolic link as readily as
        # a file, so a committed .claude/settings.json -> /dev/zero made
        # plugins_in read until memory ran out. A link -- even to a file that
        # enables the plugin -- and a file past the cap read as nothing.
        for kind in ("link", "oversize"):
            with self.subTest(kind=kind), Sandbox() as sb:
                root = sb.add_root("work/a")
                sb.set_projects(project("tracked"))
                os.makedirs(os.path.join(root, ".claude"))
                path = os.path.join(root, ".claude", "settings.json")
                body = {"enabledPlugins": {PLUGIN: True}}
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
                r = sb.run("install.sh")
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(local_installs(sb, root), [["plugin", "install", PLUGIN, "--scope", "local"]])

    def test_a_settings_file_linked_to_a_device_or_a_fifo_does_not_hang(self):
        for kind in ("dev-zero", "fifo"):
            with self.subTest(kind=kind), Sandbox() as sb:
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
                # The stub claude would open the FIFO itself to enable the
                # plugin there; what is under test is install.sh reading it.
                sb.extra_env["STUB_CLAUDE_FAIL"] = "plugin install"
                r = sb.run("install.sh")
                self.assertEqual(local_installs(sb, root), [["plugin", "install", PLUGIN, "--scope", "local"]],
                                 r.stdout + r.stderr)


if __name__ == "__main__":
    unittest.main()
