"""dev/demo/: the invented project a README GIF shows Claude reviewing.

The project is seeded into a public repository, so what is pinned here is what
the recording depends on: the default branch's tests pass, the pull request
carries one real slip (a tip truncated instead of rounded) that its own test
does not catch, and the content file names the issues and the branch the
seeding reads. Offline throughout: the project is copied to a temp directory
and run there, never from the checkout.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

from _load import ROOT

DEMO = os.path.join(ROOT, "dev", "demo")


def _copy_over(src, dst):
    shutil.copytree(src, dst, dirs_exist_ok=True,
                    ignore=shutil.ignore_patterns("__pycache__"))


def _python(cwd, *args):
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1")
    return subprocess.run([sys.executable, *args], cwd=cwd, env=env,
                          capture_output=True, text=True)


class ProjectTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.main = os.path.join(self.tmp, "main")
        _copy_over(os.path.join(DEMO, "project", "main"), self.main)
        self.combined = os.path.join(self.tmp, "combined")
        _copy_over(os.path.join(DEMO, "project", "main"), self.combined)
        _copy_over(os.path.join(DEMO, "project", "add-tip"), self.combined)

    def test_main_tests_pass(self):
        r = _python(self.main, "-m", "unittest", "discover", "-s", "tests", "-t", ".")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_the_pull_request_has_the_slip_a_reviewer_catches(self):
        code = ("from tipsplit.tip import with_tip;"
                "print(with_tip(999, 15), with_tip(1000, 15))")
        r = _python(self.combined, "-c", code)
        self.assertEqual(r.returncode, 0, r.stderr)
        # 999 * 1.15 = 1148.85: truncated to 1148, where rounding gives 1149.
        self.assertEqual(r.stdout.split(), ["1148", "1150"])

    def test_the_pull_request_tests_pass_and_miss_the_slip(self):
        r = _python(self.combined, "-m", "unittest", "discover", "-s", "tests", "-t", ".")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_content_names_three_issues_one_assigned(self):
        with open(os.path.join(DEMO, "content.json"), encoding="utf-8") as f:
            content = json.load(f)
        self.assertEqual(content["branch"], "add-tip")
        self.assertTrue(content["pr"]["title"])
        self.assertEqual(len(content["issues"]), 3)
        self.assertEqual(sum(1 for i in content["issues"] if i.get("assignToOwner")), 1)

BIN = os.path.join(ROOT, "bin", "antler")
RUN = os.path.join(DEMO, "run.sh")
ENV = os.path.join(DEMO, "env.sh")
REPO = "octo-sample/antler-demo"
CRED = "sample-github"


def _needs_bin(test):
    return unittest.skipUnless(os.path.exists(BIN), "bin/antler not built; ./dev/build-go.sh")(test)


def _run(*args, env=None):
    e = dict(os.environ)
    for k in ("ANTLER_VAULT", "ANTLER_CONFIG", "XDG_CONFIG_HOME"):
        e.pop(k, None)
    e.update(env or {})
    return subprocess.run(["bash", RUN, *args], env=e, capture_output=True, text=True)


def _lines(out):
    return dict(l.split("=", 1) for l in out.splitlines() if "=" in l)


class RunTest(unittest.TestCase):
    def setUp(self):
        self.tree = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tree, ignore_errors=True)

    def _load(self, *parts):
        with open(os.path.join(self.tree, *parts), encoding="utf-8") as f:
            return json.load(f)

    @_needs_bin
    def test_prepare_writes_one_profile_naming_the_repo_and_credential(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        prof = self._load("xdg", "antler", "profiles", "demo.json")
        self.assertEqual(prof["organisations"]["demo"]["defaults"]["github"]["repos"], [REPO])
        self.assertEqual(prof["sources"]["github-com"]["credentialKey"], CRED)
        self.assertEqual(self._load("xdg", "antler", "config.json"),
                         {"defaultOrganisation": "demo"})

    @_needs_bin
    def test_only_the_demo_profile_resolves(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        home = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, home, ignore_errors=True)
        # A person's own ANTLER_PROFILE_PATH adds profiles rather than
        # replacing them: it stays set here, pointing at a valid decoy, and
        # demo_run must remove it.
        decoy = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, decoy, ignore_errors=True)
        with open(os.path.join(decoy, "decoy.json"), "w") as f:
            json.dump({"schema": "3.7", "name": "decoy", "confidential": False,
                       "sources": {"gh": {"kind": "github", "host": "api.github.com",
                                          "credentialKey": "decoy-cred",
                                          "contract": "github-saas-v3", "public": True}},
                       "organisations": {"decoy": {"roles": {"issues": "gh", "code": "gh"}}}}, f)
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("ANTLER_", "XDG_"))}
        env["HOME"] = home
        env["ANTLER_PROFILE_PATH"] = decoy
        out = subprocess.run(
            ["bash", "-c", 'source "$1"; demo_run "$2" /x/v.enc "$3" context --list --json',
             "x", ENV, self.tree, BIN],
            env=env, capture_output=True, text=True)
        self.assertEqual(out.returncode, 0, out.stderr)
        data = json.loads(out.stdout)
        self.assertEqual([p["name"] for p in data["profiles"]], ["demo"])
        self.assertEqual([(s["name"], s["credentialKey"]) for s in data["sources"]],
                         [("github-com", CRED)])
        orgs = {o["name"]: o for o in data["organisations"]}
        self.assertEqual(list(orgs), ["demo"])
        self.assertTrue(orgs["demo"]["resolvable"])

    @_needs_bin
    def test_env_points_the_vault_at_the_real_one(self):
        cases = [
            ({"ANTLER_VAULT": "/x/v.enc"}, "/x/v.enc"),
            ({"ANTLER_CONFIG": "/y/config.json"}, "/y/credentials.enc"),
            ({"XDG_CONFIG_HOME": "/z"}, "/z/antler/credentials.enc"),
        ]
        for env, want in cases:
            tree = tempfile.mkdtemp()
            self.addCleanup(shutil.rmtree, tree, ignore_errors=True)
            r = _run("--prepare-only", tree, REPO, CRED, env=env)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(_lines(r.stdout)["ANTLER_VAULT"], want)

    def test_bad_arguments_are_refused(self):
        for repo, cred in (("a/b c", CRED), ("../x", CRED), ("nobody", CRED), (REPO, 'a"b')):
            r = _run("--prepare-only", self.tree, repo, cred)
            self.assertEqual(r.returncode, 2, (repo, cred, r.stderr))
            self.assertEqual(os.listdir(self.tree), [])

    def test_template_carries_only_placeholders(self):
        with open(os.path.join(DEMO, "profile.template.json"), encoding="utf-8") as f:
            t = json.load(f)
        self.assertEqual(t["sources"]["github-com"]["credentialKey"], "your-github-credential")
        self.assertEqual(t["organisations"]["demo"]["defaults"]["github"]["repos"],
                         ["your-account/your-repo"])

    def test_scripts_parse(self):
        for f in (RUN, ENV):
            r = subprocess.run(["bash", "-n", f], capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)

    def test_a_stale_binary_is_refused(self):
        fake = os.path.join(self.tree, "antler")
        with open(fake, "w") as f:
            f.write("#!/bin/sh\necho 'antler 0.0.1 (x, y)'\n")
        os.chmod(fake, 0o755)
        plugin = os.path.join(ROOT, ".claude-plugin", "plugin.json")
        for path in (fake, os.path.join(self.tree, "missing")):
            r = subprocess.run(
                ["bash", "-c", 'source "$1"; demo_check_binary "$2" "$3"', "x", ENV, path, plugin],
                capture_output=True, text=True)
            self.assertEqual(r.returncode, 1, r.stderr)
            self.assertIn("./dev/build-go.sh", r.stderr)

    @_needs_bin
    def test_prepare_refuses_a_tree_that_is_not_empty(self):
        keep = os.path.join(self.tree, "keep")
        with open(keep, "w") as f:
            f.write("mine")
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 1)
        with open(keep) as f:
            self.assertEqual(f.read(), "mine")
        self.assertEqual(os.listdir(self.tree), ["keep"])

    @_needs_bin
    def test_state_names_a_file_whose_parent_exists(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        state = _lines(r.stdout)["ANTLER_STATE"]
        self.assertFalse(os.path.isdir(state), state)
        self.assertTrue(os.path.isdir(os.path.dirname(state)), state)

    @_needs_bin
    def test_claude_connectors_are_off_in_the_demo_config(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIs(self._load("claude", "settings.json")["disableClaudeAiConnectors"], True)

    @_needs_bin
    def test_the_clone_is_placed_in_the_demo_project(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        tree = os.path.realpath(self.tree)
        clone = os.path.join(tree, "work", "antler-demo")
        os.mkdir(clone)
        home = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, home, ignore_errors=True)
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("ANTLER_", "XDG_"))}
        env["HOME"] = home
        out = subprocess.run(
            ["bash", "-c", 'source "$1"; cd "$4"; demo_run "$2" /x/v.enc "$3" context --json',
             "x", ENV, tree, BIN, clone],
            env=env, capture_output=True, text=True)
        self.assertEqual(out.returncode, 0, out.stderr)
        got = json.loads(out.stdout)
        self.assertEqual((got["project"], got["rule"], got["placed"]), ("demo-walk", "roots", True), out.stdout)

    def test_the_callers_claude_variables_do_not_reach_the_demo(self):
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("ANTLER_", "XDG_", "ANTHROPIC_", "CLAUDE"))}
        env.update({"ANTHROPIC_API_KEY": "x", "ANTHROPIC_BASE_URL": "x",
                    "CLAUDE_CODE_USE_BEDROCK": "1", "CLAUDECODE": "1",
                    "CLAUDE_CONFIG_DIR": "/elsewhere"})
        out = subprocess.run(
            ["bash", "-c", 'source "$1"; demo_run "$2" /x/v.enc env', "x", ENV, self.tree],
            env=env, capture_output=True, text=True)
        self.assertEqual(out.returncode, 0, out.stderr)
        got = _lines(out.stdout)
        self.assertEqual(got["CLAUDE_CONFIG_DIR"], self.tree + "/claude")
        self.assertEqual([k for k in got if k.startswith(("ANTHROPIC_", "CLAUDE")) and k != "CLAUDE_CONFIG_DIR"], [])

    def _again(self, tree):
        log = os.path.join(self.tree, "claude.log")
        stub = os.path.join(self.tree, "stub")
        os.makedirs(stub, exist_ok=True)
        path = os.path.join(stub, "claude")
        with open(path, "w") as f:
            f.write('#!/bin/sh\necho "claude $PWD $CLAUDE_CONFIG_DIR" >> "%s"\n' % log)
        os.chmod(path, 0o755)
        r = _run("--again", tree, env={"PATH": stub + os.pathsep + os.environ["PATH"]})
        return r, log

    def test_again_refuses_a_tree_without_the_profile(self):
        tree = os.path.join(self.tree, "t")
        os.makedirs(os.path.join(tree, "work", "antler-demo"))
        r, log = self._again(tree)
        self.assertEqual(r.returncode, 1, r.stderr)
        self.assertIn("demo.json", r.stderr)
        self.assertFalse(os.path.exists(log))

    @_needs_bin
    def test_again_refuses_a_tree_without_exactly_one_clone(self):
        for clones in ((), ("a", "b")):
            tree = tempfile.mkdtemp(dir=self.tree)
            r = _run("--prepare-only", tree, REPO, CRED)
            self.assertEqual(r.returncode, 0, r.stderr)
            for c in clones:
                os.mkdir(os.path.join(tree, "work", c))
            r, log = self._again(tree)
            self.assertEqual(r.returncode, 1, r.stderr)
            self.assertIn("exactly one clone", r.stderr)
            self.assertFalse(os.path.exists(log))

    @_needs_bin
    def test_again_starts_claude_in_the_clone_under_the_demo_environment(self):
        r = _run("--prepare-only", self.tree, REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        os.mkdir(os.path.join(self.tree, "work", "antler-demo"))
        r, log = self._again(self.tree)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "")
        tree = os.path.realpath(self.tree)
        with open(log) as f:
            got = f.read().split()
        self.assertEqual(got[0], "claude")
        self.assertEqual([os.path.realpath(x) for x in got[1:]],
                         [tree + "/work/antler-demo", tree + "/claude"])


SEED = os.path.join(DEMO, "seed.sh")


def _seed(*args, env=None):
    e = dict(os.environ)
    e.update(env or {})
    return subprocess.run(["bash", SEED, *args], env=e, capture_output=True, text=True)


class SeedTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)

    def test_print_lists_the_steps_in_order(self):
        r = _seed("--print", REPO, CRED)
        self.assertEqual(r.returncode, 0, r.stderr)
        lines = r.stdout.splitlines()
        self.assertTrue(lines[0].startswith("#"), lines[0])
        cmds = [l for l in lines if not l.startswith("#")]
        self.assertIn("git ls-remote --heads https://github.com/octo-sample/antler-demo.git", cmds[0])
        issues = [l for l in lines if l.startswith("antler issue create --project octo-sample/antler-demo")]
        self.assertEqual(len(issues), 3)
        self.assertEqual(sum(1 for l in issues if "--assignee octo-sample" in l), 1)
        self.assertTrue(lines[-1].startswith(
            "antler pr create --project octo-sample --repo antler-demo --from add-tip --to main"))
        self.assertFalse([l for l in lines if "--yes" in l])
        antler = [l for l in lines if l.startswith("antler ")]
        self.assertEqual(len(antler), 4)
        self.assertFalse([l for l in antler if "--description -" in l or "<<<" in l])

    def test_both_commits_carry_the_owners_noreply_identity(self):
        r = _seed("--print", REPO, CRED)
        commits = [l for l in r.stdout.splitlines() if " commit -m " in l]
        self.assertEqual(len(commits), 2)
        for l in commits:
            self.assertIn("user.name=octo-sample", l)
            self.assertIn("user.email=octo-sample@users.noreply.github.com", l)

    def test_print_runs_nothing(self):
        log = os.path.join(self.tmp, "log")
        stub = os.path.join(self.tmp, "stubs")
        os.mkdir(stub)
        for name in ("git", "antler"):
            path = os.path.join(stub, name)
            with open(path, "w") as f:
                f.write('#!/bin/sh\necho "%s $*" >> "%s"\n' % (name, log))
            os.chmod(path, 0o755)
        path = stub + os.pathsep + os.path.dirname(shutil.which("python3")) + os.pathsep + "/usr/bin:/bin"
        r = _seed("--print", REPO, CRED, env={"PATH": path})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(os.path.exists(log) and os.path.getsize(log) > 0)

    def test_seed_refuses_bad_arguments(self):
        for repo, cred in (("a/b c", CRED), ("../x", CRED), ("nobody", CRED), (REPO, 'a"b')):
            for extra in ((), ("--print",)):
                r = _seed(*extra, repo, cred)
                self.assertEqual(r.returncode, 2, (repo, cred, extra, r.stderr))

    def test_seed_parses(self):
        r = subprocess.run(["bash", "-n", SEED], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)


if __name__ == "__main__":
    unittest.main()
