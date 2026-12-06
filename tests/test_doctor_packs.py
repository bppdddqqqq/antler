"""doctor.sh's Packs section: each installed pack, how far behind its last fetch
saw it, whether Claude Code knows its marketplace -- and the daily fetch that
makes "behind" mean something, which must never wait on a person (ruling 7).

Only this section's lines are asserted; the rest of doctor.sh runs against
stubs and may warn about anything. The fetch is git's, and the sandbox's git
stub records it instead of reaching a network.
"""
import json
import os
import time
import unittest

from installer_sandbox import Sandbox

PACK = "example-pack"


def section(out):
    lines = out.splitlines()
    start = lines.index("Packs")
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def git_pack(sb, name=PACK, plugins=("org-example-org",), **extra):
    d = os.path.join(sb.packs_dir(), name)
    for p in plugins:
        sb.add_pack_plugin(name, p)
    os.makedirs(d, exist_ok=True)
    sb.git("init", "-q", d)
    r = {"name": name, "source": "git", "origin": "git https://example.invalid/%s.git@main" % name,
         "version": "4.2.0", "installed": "2026-10-15T00:00:00Z", "dir": d,
         "marketplace": name if plugins else "", "plugins": list(plugins), "profiles": [],
         "behind": 0, "fetched": "2026-10-15T00:00:00Z"}
    r.update(extra)
    return r


def known(sb, *names):
    sb.set_known_marketplaces({n: {"source": {"source": "directory",
                                              "path": os.path.join(sb.packs_dir(), n)}}
                               for n in names})


def fresh_fetch_head(d, age=0):
    p = os.path.join(d, ".git", "FETCH_HEAD")
    with open(p, "w") as f:
        f.write("")
    t = time.time() - age
    os.utime(p, (t, t))


class DoctorReportsPacks(unittest.TestCase):
    def test_no_packs_is_ok(self):
        with Sandbox(real_doctor=True) as sb:
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("ok    no packs installed", out)

    def test_a_healthy_pack_is_ok_with_its_version_and_origin(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            known(sb, PACK)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("ok    %s 4.2.0 (git https://example.invalid/%s.git@main)" % (PACK, PACK), out)
            self.assertNotIn("warn", out)
            self.assertNotIn("FAIL", out)

    def test_a_behind_pack_warns_with_the_update_command(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, behind=3)])
            known(sb, PACK)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("warn", out)
            self.assertIn("3 commits behind", out)
            self.assertIn("antler pack update " + PACK, out)

    def test_one_commit_behind_is_singular(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, behind=1)])
            known(sb, PACK)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn(PACK + " is 1 commit behind", out)

    def test_a_broken_pack_fails(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([{"name": PACK, "dir": os.path.join(sb.packs_dir(), PACK), "source": "",
                           "origin": "", "version": "", "installed": "", "marketplace": "",
                           "plugins": [], "profiles": [], "error": "profiles/x.json: bad"}])
            r = sb.run("doctor.sh", "--offline")
            out = section(r.stdout)
            self.assertIn("FAIL", out)
            self.assertIn("profiles/x.json: bad", out)
            self.assertEqual(r.returncode, 1)

    def test_a_pack_marketplace_not_registered_warns(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            known(sb, "some-other")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("warn", out)
            self.assertIn(PACK + " offers plugins, but Claude Code does not know its marketplace " + PACK, out)
            self.assertIn("./install.sh", out)

    def test_an_unreadable_known_marketplaces_file_is_reported(self):
        # Final review finding 8: install.sh adds nothing then, so this is
        # where the person learns why.
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            os.makedirs(sb.plugins_dir, exist_ok=True)
            with open(os.path.join(sb.plugins_dir, "known_marketplaces.json"), "w") as f:
                f.write("{not json")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("known_marketplaces.json cannot be read", out)
            self.assertNotIn("does not know its marketplace", out)

    def test_two_packs_providing_one_plugin_warn(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, name="a-pack"), git_pack(sb, name="b-pack")])
            known(sb, "a-pack", "b-pack")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            warned = [l for l in out.splitlines() if "org-example-org" in l and "warn" in l]
            self.assertEqual(len(warned), 1, out)
            self.assertIn("a-pack", warned[0])
            self.assertIn("b-pack", warned[0])

    def test_a_row_for_a_profile_directory_is_not_a_pack(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([{"name": "", "source": "path", "origin": sb.home, "dir": sb.home,
                           "marketplace": "", "plugins": [], "profiles": ["x"]}])
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("ok    no packs installed", out)

    def test_offline_skips_the_fetch(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            sb.run("doctor.sh", "--offline")
            self.assertEqual(sb.fetches(), [])

    def test_a_stale_pack_is_fetched_unattended(self):
        with Sandbox(real_doctor=True) as sb:
            p = git_pack(sb)
            sb.set_packs([p])
            fresh_fetch_head(p["dir"], age=2 * 86400)
            sb.run("doctor.sh")
            fetches = sb.fetches()
            self.assertEqual(len(fetches), 1, fetches)
            argv, env = fetches[0]["argv"], fetches[0]["env"]
            self.assertEqual(argv, ["-c", "core.fsmonitor=false", "-C", p["dir"], "fetch", "--quiet",
                                    "--no-recurse-submodules", "--tags", "--force", "origin"])
            self.assertEqual(env["GIT_TERMINAL_PROMPT"], "0")
            self.assertEqual(env["GIT_SSH_COMMAND"], "ssh -o BatchMode=yes")
            self.assertEqual(env["GIT_ALLOW_PROTOCOL"], "file:git:http:https:ssh")

    def test_a_pack_never_fetched_is_fetched(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            sb.run("doctor.sh")
            self.assertEqual(len(sb.fetches()), 1)

    def test_a_fresh_fetch_head_is_not_fetched_again(self):
        with Sandbox(real_doctor=True) as sb:
            p = git_pack(sb)
            sb.set_packs([p])
            fresh_fetch_head(p["dir"], age=60)
            sb.run("doctor.sh")
            self.assertEqual(sb.fetches(), [])

    def test_a_file_pack_is_never_fetched(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, source="file", origin="file example-pack-4.2.0.zip")])
            sb.run("doctor.sh")
            self.assertEqual(sb.fetches(), [])

    def test_the_persons_own_ssh_command_is_left_alone(self):
        for how in ("GIT_SSH_COMMAND", "GIT_SSH", "core.sshCommand"):
            with self.subTest(how=how), Sandbox(real_doctor=True) as sb:
                p = git_pack(sb)
                sb.set_packs([p])
                if how == "core.sshCommand":
                    sb.git("-C", p["dir"], "config", "core.sshCommand", "ssh -i /k")
                else:
                    sb.extra_env[how] = "ssh -i /k"
                sb.run("doctor.sh")
                fetches = sb.fetches()
                self.assertEqual(len(fetches), 1)
                self.assertEqual(fetches[0]["env"]["GIT_TERMINAL_PROMPT"], "0")
                self.assertNotEqual(fetches[0]["env"]["GIT_SSH_COMMAND"], "ssh -o BatchMode=yes")

    def test_a_failed_fetch_warns_with_gits_first_line(self):
        with Sandbox(real_doctor=True) as sb:
            sb.git_fetch_fail = "fatal: could not read Username"
            sb.set_packs([git_pack(sb)])
            known(sb, PACK)
            r = sb.run("doctor.sh")
            out = section(r.stdout)
            self.assertIn("warn", out)
            self.assertIn("fatal: could not read Username", out)
            self.assertNotIn("second line", out)
            self.assertNotIn("FAIL", out)

    def test_a_failed_fetch_never_prints_a_urls_userinfo(self):
        # git's complaint can name the remote, and a hand-edited .git/config
        # or a record from before antler refused one can carry a password.
        with Sandbox(real_doctor=True) as sb:
            sb.git_fetch_fail = ("fatal: unable to access 'https://me:s3cr3t-token@git.example.invalid/p.git/': "
                                 "Could not resolve host")
            sb.set_packs([git_pack(sb)])
            known(sb, PACK)
            for _ in range(2):  # the fetch, then the day's stamp
                out = section(sb.run("doctor.sh").stdout)
                self.assertIn("https://git.example.invalid/p.git/", out)
                self.assertNotIn("s3cr3t-token", out)
                self.assertNotIn("me@", out)

    def test_a_same_named_marketplace_elsewhere_warns_with_the_remove_command(self):
        for entry in ({"source": {"source": "github", "repo": "example/" + PACK},
                       "installLocation": "/nowhere/marketplaces/" + PACK},
                      {"source": {"source": "directory", "path": "/nowhere/else"}}):
            with self.subTest(entry=entry), Sandbox(real_doctor=True) as sb:
                sb.set_packs([git_pack(sb)])
                sb.set_known_marketplaces({PACK: entry})
                out = section(sb.run("doctor.sh", "--offline").stdout)
                self.assertIn("knows a different marketplace named " + PACK, out)
                self.assertIn("claude plugin marketplace remove " + PACK, out)
                self.assertNotIn("does not know its marketplace", out)

    def test_a_failed_fetch_is_not_retried_within_a_day(self):
        with Sandbox(real_doctor=True) as sb:
            sb.git_fetch_fail = "fatal: unable to access"
            sb.set_packs([git_pack(sb)])
            sb.run("doctor.sh")
            self.assertEqual(len(sb.fetches()), 1)
            out = section(sb.run("doctor.sh").stdout)
            self.assertEqual(len(sb.fetches()), 1, "fetched again inside a day")
            self.assertIn("fatal: unable to access", out)
            stamp = os.path.join(sb.home, ".cache", "antler", "doctor-fetch", PACK)
            self.assertIn("rm " + stamp, out)
            t = time.time() - 2 * 86400
            os.utime(stamp, (t, t))
            sb.run("doctor.sh")
            self.assertEqual(len(sb.fetches()), 2)

    def test_a_fetch_that_works_again_clears_its_stamp(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            stamps = os.path.join(sb.home, ".cache", "antler", "doctor-fetch")
            os.makedirs(stamps)
            stamp = os.path.join(stamps, PACK)
            with open(stamp, "w") as f:
                f.write("old failure\n")
            t = time.time() - 2 * 86400
            os.utime(stamp, (t, t))
            out = section(sb.run("doctor.sh").stdout)
            self.assertEqual(len(sb.fetches()), 1)
            self.assertFalse(os.path.exists(stamp))
            self.assertNotIn("old failure", out)

    def test_a_pack_without_plugins_still_registered_warns(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, plugins=())])
            known(sb, PACK)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("%s offers no plugins now, but Claude Code still has its marketplace %s registered"
                          % (PACK, PACK), out)
            self.assertIn("claude plugin marketplace remove " + PACK, out)

    def test_a_pack_without_plugins_and_no_registration_says_nothing_of_it(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, plugins=())])
            known(sb, "some-other")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertNotIn("warn", out)


class DoctorContainsPackPlugins(unittest.TestCase):
    def org_section(self, out):
        lines = out.splitlines()
        rest = lines[lines.index("Organisation skills") + 1:]
        end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
        return "\n".join(rest[:end])

    def test_a_pack_organisation_plugin_at_user_scope_fails(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb)])
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {"org-example-org@" + PACK: True}}, f)
            r = sb.run("doctor.sh", "--offline")
            self.assertIn("org-example-org@" + PACK + " is enabled at user scope", self.org_section(r.stdout))
            self.assertEqual(r.returncode, 1)

    def test_a_gone_packs_organisation_plugin_at_user_scope_fails(self):
        with Sandbox(real_doctor=True) as sb:
            known(sb, "gone-pack")
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {"org-example-org@gone-pack": True}}, f)
            r = sb.run("doctor.sh", "--offline")
            self.assertIn("org-example-org@gone-pack is enabled at user scope", self.org_section(r.stdout))

    def test_a_broken_packs_organisation_plugin_at_user_scope_fails(self):
        with Sandbox(real_doctor=True) as sb:
            d = os.path.join(sb.packs_dir(), PACK)
            os.makedirs(d)
            sb.set_packs([{"name": PACK, "dir": d, "source": "", "origin": "", "version": "",
                           "installed": "", "marketplace": "", "plugins": [], "profiles": [],
                           "error": "broken"}])
            known(sb, PACK)
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {"org-example-org@" + PACK: True}}, f)
            r = sb.run("doctor.sh", "--offline")
            self.assertIn("org-example-org@" + PACK + " is enabled at user scope", self.org_section(r.stdout))
            self.assertEqual(r.returncode, 1)

    def test_a_pack_project_plugin_at_user_scope_fails(self):
        # Final review finding 7.
        with Sandbox(real_doctor=True) as sb:
            sb.set_packs([git_pack(sb, plugins=("org-example-org", "project-p"))])
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {"project-p@" + PACK: True, "project-p@someone-else": True}}, f)
            r = sb.run("doctor.sh", "--offline")
            out = self.org_section(r.stdout)
            self.assertIn("project-p@" + PACK + " is enabled at user scope", out)
            self.assertNotIn("project-p@someone-else", out)
            self.assertEqual(r.returncode, 1)

    def test_a_pack_organisation_skill_in_the_global_directory_fails(self):
        with Sandbox(real_doctor=True) as sb:
            p = git_pack(sb)
            os.makedirs(os.path.join(p["dir"], "plugins", "org-example-org", "skills", "example-notes"))
            sb.set_packs([p])
            os.makedirs(os.path.join(sb.home, ".claude", "skills", "example-notes"))
            r = sb.run("doctor.sh", "--offline")
            out = self.org_section(r.stdout)
            self.assertIn("example-notes is in " + os.path.join(sb.home, ".claude", "skills"), out)
            self.assertEqual(r.returncode, 1)


if __name__ == "__main__":
    unittest.main()
