"""A tool linked into a linked worktree is reported before it dangles (#222).

`~/.local/bin/antler` pointing into a linked worktree works until the worktree is
removed, and then `antler` is "command not found" everywhere -- which one
consumer read as the VPN dropping. doctor.sh names both states: the link that
will dangle (warn) and the one that already does (FAIL). install.sh, run from
a linked worktree, says so before it links.

Only the Tools section is asserted: the rest of doctor.sh runs against a
sandbox with stub binaries and may warn about anything.
"""
import os
import subprocess
import unittest

from installer_sandbox import Sandbox


def section(out, title="Tools"):
    lines = out.splitlines()
    start = lines.index(title)
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def bin_dir(sb):
    return os.path.join(sb.home, ".local", "bin")


def link_antler(sb, target):
    os.makedirs(bin_dir(sb), exist_ok=True)
    os.symlink(target, os.path.join(bin_dir(sb), "antler"))


def run(sb, script, *args):
    """Run a script with $BIN_DIR on PATH, so `command -v antler` can find the link."""
    env = sb.env()
    env["PATH"] = bin_dir(sb) + os.pathsep + env["PATH"]
    return subprocess.run([script, *args], env=env, capture_output=True, text=True, timeout=120)


def checkout_with_worktree(sb):
    """Make the sandbox's checkout a git repository with a linked worktree of it."""
    sb.git("-C", sb.src, "init", "-q")
    sb.git("-C", sb.src, "add", "-A")
    sb.git("-C", sb.src, "commit", "-q", "-m", "checkout")
    return sb.add_worktree(sb.src, "wt")


class DoctorReportsWorktreeLinks(unittest.TestCase):
    def test_a_dangling_link_fails_by_name_rather_than_as_missing(self):
        with Sandbox(real_doctor=True) as sb:
            gone = os.path.join(sb.home, "removed-worktree", "bin", "antler")
            link_antler(sb, gone)
            r = run(sb, os.path.join(sb.src, "doctor.sh"), "--offline")
            out = section(r.stdout)
            self.assertIn("FAIL", out)
            self.assertIn("dangling", out)
            self.assertIn(gone, out)
            self.assertNotIn("not on your PATH", out)
            self.assertEqual(r.returncode, 1)

    # Where a link points is a developer's question (--dev, E6); a dangling
    # one is "command not found" for anybody, so it fails in every mode.
    def test_a_users_run_does_not_ask_where_the_link_points(self):
        with Sandbox(real_doctor=True) as sb:
            wt = checkout_with_worktree(sb)
            link_antler(sb, os.path.join(wt, "bin", "antler"))
            out = section(run(sb, os.path.join(sb.src, "doctor.sh"), "--offline").stdout)
            self.assertNotIn("linked worktree", out)
            self.assertNotIn("warn", out)

    def test_a_link_into_another_linked_worktree_warns(self):
        with Sandbox(real_doctor=True) as sb:
            wt = checkout_with_worktree(sb)
            link_antler(sb, os.path.join(wt, "bin", "antler"))
            out = section(run(sb, os.path.join(sb.src, "doctor.sh"), "--offline", "--dev").stdout)
            self.assertIn("linked worktree", out)
            self.assertIn(wt, out)

    def test_a_link_into_the_worktree_doctor_runs_from_warns_rather_than_ok(self):
        with Sandbox(real_doctor=True) as sb:
            wt = checkout_with_worktree(sb)
            link_antler(sb, os.path.join(wt, "bin", "antler"))
            out = section(run(sb, os.path.join(wt, "doctor.sh"), "--offline", "--dev").stdout)
            antler = [l for l in out.splitlines() if "antler" in l and ("ok" in l or "warn" in l)]
            self.assertTrue(antler, out)
            self.assertIn("warn", antler[0])
            self.assertIn("linked worktree", out)

    def test_a_link_into_a_main_checkout_is_ok(self):
        with Sandbox(real_doctor=True) as sb:
            checkout_with_worktree(sb)
            link_antler(sb, os.path.join(sb.src, "bin", "antler"))
            out = section(run(sb, os.path.join(sb.src, "doctor.sh"), "--offline").stdout)
            self.assertNotIn("linked worktree", out)
            self.assertIn("ok", out)


class InstallSaysWhenItRunsFromAWorktree(unittest.TestCase):
    def test_install_from_a_linked_worktree_says_so(self):
        with Sandbox() as sb:
            wt = checkout_with_worktree(sb)
            r = run(sb, os.path.join(wt, "install.sh"), "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("linked worktree", r.stdout + r.stderr)

    def test_a_copy_install_from_a_linked_worktree_says_nothing(self):
        # --copy leaves nothing pointing into the worktree, so nothing dangles.
        with Sandbox() as sb:
            wt = checkout_with_worktree(sb)
            r = run(sb, os.path.join(wt, "install.sh"), "--dry-run", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn("linked worktree", r.stdout + r.stderr)

    def test_install_from_a_main_checkout_says_nothing_about_worktrees(self):
        with Sandbox() as sb:
            checkout_with_worktree(sb)
            r = run(sb, os.path.join(sb.src, "install.sh"), "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn("linked worktree", r.stdout + r.stderr)


if __name__ == "__main__":
    unittest.main()
