"""doctor.sh as a user runs it: no developer's checks, and host probes that fit
the host (E6).

A fresh machine with one working profile used to get warnings only antler's
own developers could act on -- a people roster guarding this repository,
leftovers of a name the product never shipped under, contract versions --
and every source was probed at https://<host>/status, an Atlassian endpoint,
so a GitHub or GitLab profile read as "not usable yet". The developer's
checks are behind --dev now, and the probe picks its path by kind.

No probe reaches a network here: curl is a stub first on the sandbox PATH,
every host is under .invalid, and the stub records each call so a test can
see that none carries a credential.
"""
import json
import os
import shutil
import subprocess
import unittest

from _load import ROOT
from installer_sandbox import Sandbox

BUILT_ANTLER = os.path.join(ROOT, "bin", "antler")

STUB_CURL = r'''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["STUB_CURL_LOG"], "a") as f:
    f.write(json.dumps(sys.argv[1:]) + "\n")
codes = json.loads(os.environ.get("STUB_CURL_CODES") or "{}")
url = sys.argv[-1]
sys.stdout.write(codes.get(url, "000"))
'''


# An antler that answers what doctor.sh asks of a working install: one
# profile that resolves, the context the sandbox hands it, the credentials in
# $STUB_CREDENTIALS, and a write guard that answers. Each test changes one of
# those and reads what doctor.sh makes of it.
STUB_ANTLER = r'''#!/usr/bin/env python3
import json, os, sys
a = sys.argv[1:]
ctx = json.load(open(os.environ["STUB_ANTLER_CONTEXT"]))
if a[:1] == ["--version"]:
    print("antler %s (stub)" % (os.environ.get("STUB_ANTLER_VERSION") or "0.0.0"))
elif a[:3] == ["context", "--list", "--json"]:
    json.dump(ctx, sys.stdout)
elif a[:3] == ["pack", "list", "--json"]:
    json.dump(ctx.get("packs", []), sys.stdout)
elif a[:3] == ["profile", "list", "--json"]:
    json.dump([{"name": "acme"}], sys.stdout)
elif a == ["context"]:
    if os.environ.get("STUB_AMBIGUOUS"):
        sys.exit(1)
    print("organisation  acme")
elif a[:4] == ["auth", "list", "--json", "--all"]:
    json.dump({"credentials": json.loads(os.environ.get("STUB_CREDENTIALS") or "[]")}, sys.stdout)
elif a[:1] == ["__write-commands"]:
    print("{}")
elif a[:2] == ["__guard", "--front"] and not os.environ.get("STUB_NO_GUARD"):
    sys.stdin.read()
    sys.stdout.write("antler __guard 1\n")
else:
    sys.exit(1)
'''


def installed(sb):
    """install.sh run in the sandbox with the stub doctor, then the real doctor.sh
    and the stub antler above in its checkout: a working install to break."""
    r = sb.run("install.sh")
    assert r.returncode == 0, r.stderr
    shutil.copy2(os.path.join(ROOT, "doctor.sh"), os.path.join(sb.src, "doctor.sh"))
    sb._write(os.path.join(sb.src, "bin", "antler"), STUB_ANTLER)


def doctor(sb, *args):
    """doctor.sh with the installed antler on PATH, from $HOME."""
    env = sb.env()
    env["PATH"] = os.path.join(sb.home, ".local", "bin") + os.pathsep + env["PATH"]
    return subprocess.run([os.path.join(sb.src, "doctor.sh"), *args], env=env, cwd=sb.home,
                          capture_output=True, text=True, timeout=300)


def warnings(out):
    return [l for l in out.splitlines() if l.startswith("  warn  ")]


def section(out, title):
    lines = out.splitlines()
    start = lines.index(title)
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def source(name, kind, host, deployment, public=False, placeholder=False):
    return {"name": name, "kind": kind, "host": host, "credentialKey": name + "-key",
            "contract": "c-" + name, "pinned": False, "version": "", "origin": "/nowhere",
            "deployment": deployment, "public": public, "placeholder": placeholder}


class TheHostProbeFitsTheSource(unittest.TestCase):
    def probe(self, sources, codes):
        with Sandbox(real_doctor=True) as sb:
            sb.context_doc["sources"] = sources
            sb._write_context()
            log = os.path.join(sb.tmp, "curl.log")
            open(log, "w").close()
            sb._write(os.path.join(sb.stubs, "curl"), STUB_CURL)
            sb.extra_env.update({"STUB_CURL_LOG": log, "STUB_CURL_CODES": json.dumps(codes)})
            r = sb.run("doctor.sh")
            with open(log) as f:
                calls = [json.loads(l) for l in f if l.strip()]
            return section(r.stdout, "antler: host reachability"), calls

    def test_each_kind_is_asked_at_an_endpoint_that_answers_without_a_credential(self):
        out, calls = self.probe([
            source("dc-jira", "jira", "jira.example.invalid", "dc"),
            source("cloud-jira", "jira", "site.example.invalid", "cloud"),
            # The same site's Confluence is the same probe, sent once.
            source("cloud-wiki", "confluence", "site.example.invalid", "cloud"),
            source("gh", "github", "gh.example.invalid", "saas", public=True),
            source("gl", "gitlab", "gl.example.invalid", "saas", public=True),
            source("ci", "jenkins", "ci.example.invalid", "dc"),
        ], {
            "https://jira.example.invalid/status": "200",
            "https://site.example.invalid/status": "200",
            "https://gh.example.invalid/meta": "200",
            # GitLab answers its version only to a signed-in caller: 401
            # proves the host, which is all this asks.
            "https://gl.example.invalid/api/v4/version": "401",
            "https://ci.example.invalid/login": "200",
        })
        self.assertEqual(sorted(c[-1] for c in calls), [
            "https://ci.example.invalid/login",
            "https://gh.example.invalid/meta",
            "https://gl.example.invalid/api/v4/version",
            "https://jira.example.invalid/status",
            "https://site.example.invalid/status",
        ])
        for c in calls:
            # -q first: no ~/.curlrc may add a header or a user.
            self.assertEqual(c[0], "-q", c)
            for never in ("-u", "--user", "-H", "--header", "-n", "--netrc", "--netrc-optional",
                          "-b", "--cookie", "-K", "--config", "-E", "--cert", "--oauth2-bearer"):
                self.assertNotIn(never, c)
            self.assertNotIn("Authorization", " ".join(c))
        self.assertIn("gl (gitlab)  (gl.example.invalid, HTTP 401)", out)
        self.assertNotIn("warn", out)

    def test_a_service_on_the_internet_that_does_not_answer_is_not_a_vpn_question(self):
        out, calls = self.probe([
            source("gh", "github", "gh.example.invalid", "saas", public=True),
            source("cloud-jira", "jira", "site.example.invalid", "cloud"),
        ], {})
        self.assertEqual(len(calls), 2, "the stub curl was not the one doctor.sh ran")
        self.assertIn("unreachable", out)
        self.assertIn("check your network connection, or the host's status page", out)
        self.assertNotIn("VPN", out)

    def test_an_examples_placeholder_is_not_probed_and_says_to_set_the_address(self):
        # antler says which hosts are an example's placeholders (sources[]
        # .placeholder); doctor.sh keeps no list of its own. Named under
        # .invalid like every host here, so the stub's log is the only proof.
        with Sandbox(real_doctor=True) as sb:
            sb.context_doc["profiles"] = [{"name": "atlassian", "origin": "/nowhere"}]
            sb.context_doc["sources"] = [
                source("atlassian-jira", "jira", "site.example.invalid", "cloud", placeholder=True),
                source("dc-jira", "jira", "jira.example.invalid", "dc"),
            ]
            sb._write_context()
            log = os.path.join(sb.tmp, "curl.log")
            open(log, "w").close()
            sb._write(os.path.join(sb.stubs, "curl"), STUB_CURL)
            sb.extra_env.update({"STUB_CURL_LOG": log,
                                 "STUB_CURL_CODES": json.dumps({"https://jira.example.invalid/status": "200"})})
            out = section(sb.run("doctor.sh").stdout, "antler: host reachability")
            with open(log) as f:
                calls = [json.loads(l)[-1] for l in f if l.strip()]
        self.assertEqual(calls, ["https://jira.example.invalid/status"])
        self.assertIn("skip  atlassian-jira (jira)  (site.example.invalid is an example's placeholder)", out)
        self.assertIn("set your own address first: antler setup edit atlassian --jira <your site>", out)
        self.assertNotIn("unreachable", out)

    def test_a_companys_own_server_that_does_not_answer_asks_about_the_vpn(self):
        out, _ = self.probe([
            source("dc-jira", "jira", "jira.example.invalid", "dc"),
            # A GitLab its profile does not mark public may be the company's own.
            source("gl", "gitlab", "gl.example.invalid", "saas"),
        ], {"https://gl.example.invalid/api/v4/version": "000"})
        self.assertIn("is the VPN up?", out)


def credential(where, in_scope=True):
    return {"source": "jira", "where": where, "kind": "pat", "account": "", "inScope": in_scope}


class TheSummaryCountsWhatBlocksApartFromTheRest(unittest.TestCase):
    """"Installed, but not usable yet -- N warning(s) above block real calls"
    counted every warning: a hook not wired and a completion off fpath were
    said to block calls as much as a missing token did."""

    def run_doctor(self, creds):
        with Sandbox() as sb:
            installed(sb)
            sb.extra_env["STUB_CREDENTIALS"] = json.dumps(creds)
            r = doctor(sb, "--offline")
        self.assertEqual(r.returncode, 0, r.stdout)
        return r.stdout, r.stdout.strip().splitlines()[-1]

    def test_a_missing_credential_is_counted_apart_from_the_warnings_that_block_nothing(self):
        out, last = self.run_doctor([credential("missing")])
        others = len(warnings(out)) - 1
        self.assertGreater(others, 0, "the sandbox was meant to leave warnings that block nothing")
        self.assertIn("not usable yet -- 1 warning(s) above block real calls (antler: credentials)", last)
        self.assertIn("%d other(s) do not" % others, last)

    def test_warnings_that_block_nothing_leave_the_toolchain_usable(self):
        out, last = self.run_doctor([credential("vault")])
        self.assertTrue(warnings(out))
        self.assertEqual(last, "Toolchain usable, %d warning(s)." % len(warnings(out)))

    def test_a_credential_outside_the_resolved_organisation_blocks_nothing(self):
        out, last = self.run_doctor([credential("missing", in_scope=False)])
        self.assertEqual(last, "Toolchain usable, %d warning(s)." % len(warnings(out)))

    def test_an_organisation_that_does_not_resolve_blocks(self):
        with Sandbox() as sb:
            installed(sb)
            sb.extra_env.update({"STUB_CREDENTIALS": json.dumps([credential("vault")]),
                                 "STUB_AMBIGUOUS": "1"})
            last = doctor(sb, "--offline").stdout.strip().splitlines()[-1]
        self.assertIn("1 warning(s) above block real calls (antler: profiles)", last)

    def test_each_host_that_does_not_answer_blocks(self):
        with Sandbox() as sb:
            installed(sb)
            sb.context_doc["sources"] = [source("gh", "github", "gh.example.invalid", "saas", public=True),
                                         source("gl", "gitlab", "gl.example.invalid", "saas", public=True)]
            sb._write_context()
            log = os.path.join(sb.tmp, "curl.log")
            sb._write(os.path.join(sb.stubs, "curl"), STUB_CURL)
            sb.extra_env.update({"STUB_CREDENTIALS": json.dumps([credential("vault")]),
                                 "STUB_CURL_LOG": log, "STUB_CURL_CODES": "{}"})
            last = doctor(sb).stdout.strip().splitlines()[-1]
        self.assertIn("2 warning(s) above block real calls (antler: host reachability)", last)


class APlaceholdersTokenIsSaidAsThePlaceholder(unittest.TestCase):
    """A source that still names an example's placeholder host has no token
    because none may be stored for it -- antler refuses to ask for one -- so
    "has no credential" with `antler auth setup` sent the person to a command
    that refuses it (phase 3, parked with W2). It is said as the placeholder it
    is, with the command that fills it, as the host section says it."""

    def run_doctor(self, in_scope=True, kind="jira", where="missing"):
        with Sandbox() as sb:
            installed(sb)
            sb.context_doc["profiles"] = [{"name": "atlassian", "origin": "/nowhere"}]
            sb.context_doc["sources"] = [source("atlassian-%s" % kind, kind, "site.example.invalid", "cloud",
                                                placeholder=True),
                                         source("dc-jira", "jira", "jira.example.invalid", "dc")]
            sb._write_context()
            sb.extra_env["STUB_CREDENTIALS"] = json.dumps([
                {"source": "atlassian-%s" % kind, "where": where, "kind": kind, "account": "", "inScope": in_scope},
                {"source": "dc-jira", "where": "vault", "kind": "jira", "account": "", "inScope": True},
            ])
            r = doctor(sb, "--offline")
        self.assertEqual(r.returncode, 0, r.stdout)
        return section(r.stdout, "antler: credentials"), r.stdout.strip().splitlines()[-1]

    def test_it_is_said_as_a_placeholder_with_the_edit_that_fills_it(self):
        out, last = self.run_doctor()
        self.assertIn("atlassian-jira still points at the example's placeholder site.example.invalid", out)
        self.assertIn("antler setup edit atlassian --jira <your site>", out)
        self.assertNotIn("has no credential", out)
        self.assertNotIn("antler auth setup", out)
        # Every call to it is refused until it is filled.
        self.assertIn("1 warning(s) above block real calls (antler: credentials)", last)

    def test_outside_the_resolved_organisation_it_blocks_nothing(self):
        out, last = self.run_doctor(in_scope=False)
        self.assertIn("still points at the example's placeholder", out)
        self.assertNotIn("block real calls", last)

    def test_a_token_an_older_build_stored_for_it_is_still_the_placeholder(self):
        # antler never sends it there (newClient refuses the host), so "ok"
        # would be a source that works and does not.
        out, _ = self.run_doctor(where="vault")
        self.assertIn("still points at the example's placeholder", out)
        self.assertNotIn("ok    atlassian-jira", out)

    def test_a_kind_setup_does_not_connect_is_told_to_edit_the_profile(self):
        out, _ = self.run_doctor(kind="jenkins")
        self.assertIn("antler profile show atlassian", out)
        self.assertNotIn("--jenkins", out)


class TheClaudeCodeVersionIsReported(unittest.TestCase):
    """The write queue and the orchestrator are a mod, which needs a Claude Code
    that supports plugin modules. No earliest release is recorded, so the
    version is said rather than graded."""

    def test_the_version_claude_reports_is_said(self):
        with Sandbox(real_doctor=True) as sb:
            sb._write(os.path.join(sb.stubs, "claude"),
                      "#!/bin/sh\n[ \"$1\" = --version ] && echo '9.9.9 (Claude Code)'\nexit 0\n")
            out = section(sb.run("doctor.sh", "--offline").stdout, "Claude Code plugin")
        self.assertIn("claude --version: 9.9.9 (Claude Code)", out)
        self.assertNotIn("warn  claude", out)

    def test_without_claude_on_path_nothing_is_said_about_it(self):
        with Sandbox(real_doctor=True) as sb:
            out = section(sb.run("doctor.sh", "--offline", claude=False).stdout, "Claude Code plugin")
        self.assertNotIn("claude --version", out)


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); this reads the real binary's answers")
class AUsersDefaultRunHasNothingTheyCannotActOn(unittest.TestCase):
    """install.sh, then the GitHub example imported: what a stranger has."""

    def run_doctor(self, *args):
        with Sandbox(real_doctor=False) as sb:
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            # The real doctor and binary, once the stub install has linked
            # bin/antler into the sandbox's PATH.
            shutil.copy2(os.path.join(ROOT, "doctor.sh"), os.path.join(sb.src, "doctor.sh"))
            shutil.copy2(BUILT_ANTLER, os.path.join(sb.src, "bin", "antler"))
            env = sb.env()
            env["PATH"] = os.path.join(sb.home, ".local", "bin") + os.pathsep + env["PATH"]
            imp = subprocess.run([os.path.join(sb.src, "bin", "antler"), "profile", "import",
                                  os.path.join(ROOT, "examples", "profiles", "github.json")],
                                 env=env, cwd=sb.home, capture_output=True, text=True, timeout=60)
            self.assertEqual(imp.returncode, 0, imp.stderr)
            # From $HOME: the checkout running the suite may be pinned to an
            # organisation of its own, and a user's is not.
            return subprocess.run([os.path.join(sb.src, "doctor.sh"), *args], env=env, cwd=sb.home,
                                  capture_output=True, text=True, timeout=300)

    def test_every_warning_says_what_to_do_and_none_is_a_developers(self):
        r = self.run_doctor("--offline")
        self.assertEqual(r.returncode, 0, r.stdout)
        for never in ("people roster", "contract versions", "linked worktree",
                      "not this checkout", "in this checkout but not installed",
                      "differs from what the binary generates", "VPN"):
            self.assertNotIn(never, r.stdout)
        lines = r.stdout.splitlines()
        for i, line in enumerate(lines):
            if line.startswith("  warn  "):
                nxt = lines[i + 1] if i + 1 < len(lines) else ""
                self.assertTrue(nxt.startswith("        "), "a warning with no next step: %r" % line)

    def test_dev_adds_the_developers_checks_back(self):
        out = self.run_doctor("--offline", "--dev").stdout
        self.assertIn("people roster", out)
        self.assertIn("antler: contract versions", out)
        self.assertNotIn("Left over from atl", out)


if __name__ == "__main__":
    unittest.main()
