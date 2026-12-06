"""install.sh installs a checkout's profiles/ through `antler profile import`.

A profile is configuration, not part of the binary (#258). The script never
copies a profile itself: it hands profiles/*.json to the binary, which owns
validation and the "declares its own name" rule. Copy-if-absent by default;
--force replaces, as it replaces a config file.
"""
import os
import unittest

from installer_sandbox import Sandbox


def imports(sb):
    return [c for c in sb.antler_calls() if c[:2] == ["profile", "import"]]


class InstallProfiles(unittest.TestCase):
    def test_the_checkouts_profiles_are_imported_if_absent(self):
        with Sandbox() as sb:
            sb.add_profiles("acme", "globex")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            calls = imports(sb)
            self.assertEqual(len(calls), 1, calls)
            self.assertEqual(calls[0][2], "--if-absent")
            self.assertEqual(sorted(os.path.basename(p) for p in calls[0][3:]), ["acme.json", "globex.json"])
            self.assertIn("installed acme.json", r.stdout)

    def test_force_replaces_them(self):
        with Sandbox() as sb:
            sb.add_profiles("acme")
            r = sb.run("install.sh", "--force")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(imports(sb)[0][2], "--force")

    def test_a_dry_run_imports_nothing_and_says_what_it_would(self):
        with Sandbox() as sb:
            sb.add_profiles("acme")
            r = sb.run("install.sh", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(imports(sb), [])
            self.assertIn("antler profile import --if-absent profiles/acme.json", r.stdout)

    def test_no_profiles_directory_means_no_import(self):
        with Sandbox() as sb:
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(imports(sb), [])


if __name__ == "__main__":
    unittest.main()
