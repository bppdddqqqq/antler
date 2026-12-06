"""install.sh --shells links completions for the chosen shells only.

The login shell cannot decide this ($SHELL is often not the shell somebody
types in), so the list is said out loud, and the zsh fpath NOTE follows it.
"""
import os
import subprocess
import unittest

from installer_sandbox import Sandbox

COMPLETIONS = {"bash": "comp/bash/antler", "zsh": "comp/zsh/_antler", "fish": "comp/fish/antler.fish"}


def linked(sb):
    return sorted(s for s, rel in COMPLETIONS.items()
                  if os.path.lexists(os.path.join(sb.home, rel)))


class InstallShells(unittest.TestCase):
    def test_the_default_is_every_shell(self):
        with Sandbox() as sb:
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(linked(sb), ["bash", "fish", "zsh"])

    def test_only_the_named_shells_are_linked(self):
        for args in (("--shells", "fish"), ("--shells=fish",)):
            with self.subTest(args=args), Sandbox() as sb:
                r = sb.run("install.sh", *args)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(linked(sb), ["fish"])
                self.assertNotIn("fpath", r.stdout)

    def test_a_list_names_several(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--shells", "bash,fish")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(linked(sb), ["bash", "fish"])

    def test_a_shell_dropped_from_the_list_loses_its_link_and_only_ours(self):
        with Sandbox() as sb:
            self.assertEqual(sb.run("install.sh").returncode, 0)
            foreign = os.path.join(sb.home, COMPLETIONS["bash"])
            os.remove(foreign)
            with open(foreign, "w") as f:
                f.write("# somebody else's\n")
            r = sb.run("install.sh", "--shells", "fish")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(os.path.join(sb.home, COMPLETIONS["zsh"])))
            self.assertTrue(os.path.isfile(foreign))
            self.assertTrue(os.path.islink(os.path.join(sb.home, COMPLETIONS["fish"])))

    def test_a_dropped_shell_loses_its_copy_too_unless_it_was_edited(self):
        with Sandbox() as sb:
            self.assertEqual(sb.run("install.sh", "--copy").returncode, 0)
            edited = os.path.join(sb.home, COMPLETIONS["bash"])
            with open(edited, "a") as f:
                f.write("# edited\n")
            r = sb.run("install.sh", "--copy", "--shells", "fish")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(linked(sb), ["bash", "fish"])
            self.assertFalse(os.path.islink(os.path.join(sb.home, COMPLETIONS["fish"])))

    def test_the_environment_variable_chooses_and_the_flag_beats_it(self):
        with Sandbox() as sb:
            env = dict(sb.env(), ANTLER_SHELLS="bash")
            run = lambda *a: subprocess.run([os.path.join(sb.src, "install.sh"), *a], env=env,
                                            capture_output=True, text=True, timeout=120)
            r = run()
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(linked(sb), ["bash"])
        with Sandbox() as sb:
            env = dict(sb.env(), ANTLER_SHELLS="bash")
            r = subprocess.run([os.path.join(sb.src, "install.sh"), "--shells", "zsh"], env=env,
                               capture_output=True, text=True, timeout=120)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(linked(sb), ["zsh"])

    def test_only_the_antler_spelling_of_an_override_is_read(self):
        # $DBT_SHELLS was the override's name before antler was named; it
        # names nothing now, so the default list is installed.
        for extra, want in (({"DBT_SHELLS": "fish"}, ["bash", "fish", "zsh"]),
                            ({"DBT_SHELLS": "fish", "ANTLER_SHELLS": "zsh"}, ["zsh"])):
            with self.subTest(extra=extra), Sandbox() as sb:
                env = dict(sb.env(), **extra)
                r = subprocess.run([os.path.join(sb.src, "install.sh")], env=env,
                                   capture_output=True, text=True, timeout=120)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(linked(sb), want)

    def test_an_unknown_or_empty_list_is_refused_and_installs_nothing(self):
        for args in (("--shells", "fsh"), ("--shells", ""), ("--shells",)):
            with self.subTest(args=args), Sandbox() as sb:
                r = sb.run("install.sh", *args)
                self.assertEqual(r.returncode, 2)
                self.assertIn("--shells", r.stderr)
                self.assertEqual(linked(sb), [])

    def test_the_dry_run_names_only_the_chosen_shells(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--dry-run", "--shells", "fish")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("antler.fish", r.stdout)
            self.assertNotIn("_antler", r.stdout)
            self.assertNotIn("comp/bash", r.stdout)


@unittest.skipUnless(any(os.path.exists(os.path.join(d, "zsh")) for d in ("/bin", "/usr/bin")),
                     "no zsh on the system PATH")
class DoctorZshFpath(unittest.TestCase):
    def test_no_fpath_warning_without_a_zsh_completion_installed(self):
        with Sandbox(real_doctor=True) as sb:
            r = sb.run("doctor.sh", "--offline")
            self.assertNotIn("fpath", r.stdout)

    def test_an_installed_zsh_completion_off_fpath_is_warned_about(self):
        with Sandbox(real_doctor=True) as sb:
            comp = os.path.join(sb.home, COMPLETIONS["zsh"])
            os.makedirs(os.path.dirname(comp))
            open(comp, "w").close()
            r = sb.run("doctor.sh", "--offline")
            self.assertIn("not on your fpath", r.stdout)


if __name__ == "__main__":
    unittest.main()
