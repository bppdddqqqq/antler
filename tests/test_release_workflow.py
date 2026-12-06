"""The release workflow and the go workflow build one thing, and the release
writes only where it must.

Nothing runs .github/workflows/release.yml until a tag is pushed, so a
mistake in it surfaces in the one run that publishes. What can be held
offline is held here, by reading the two files: the targets both build, that
both build them through dev/dist.sh rather than a copy of its lines, which
job may write to this repository, and how actions are pinned. Read as text
(the suite needs no YAML library); a workflow that moves its keys around
fails here first and is read again, on purpose.
"""
import os
import re
import unittest

from _load import ROOT, _load

WORKFLOWS = os.path.join(ROOT, ".github", "workflows")
GO = os.path.join(WORKFLOWS, "go.yml")
RELEASE = os.path.join(WORKFLOWS, "release.yml")
# The one repository a release is published from.
PUBLIC = "bppdddqqqq/antler"


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


def targets(text):
    """The matrix's <goos>/<goarch> entries."""
    return re.findall(r"^\s+- ([a-z0-9]+/[a-z0-9]+)\s*$", text, re.M)


def header(text):
    """Everything above the top-level jobs: key."""
    return text[:text.index("\njobs:\n")]


def jobs(text):
    """{job id: its text}, cut from the top-level jobs: mapping by indentation."""
    out, cur = {}, None
    for line in text[text.index("\njobs:\n") + len("\njobs:\n"):].splitlines():
        m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
        if m:
            cur = m.group(1)
            out[cur] = ""
        elif line and not line.startswith(" ") and not line.startswith("#"):
            break
        elif cur is not None:
            out[cur] += line + "\n"
    return out


class OneBuild(unittest.TestCase):
    def test_both_workflows_build_the_same_targets(self):
        go, release = targets(read(GO)), targets(read(RELEASE))
        self.assertEqual(len(go), 5, go)
        self.assertEqual(len(set(go)), len(go), go)
        self.assertEqual(sorted(go), sorted(release))

    def test_the_formulas_platforms_are_built(self):
        formula = _load("gen_formula", os.path.join(ROOT, "dev", "gen-formula.py"))
        built = set(targets(read(RELEASE)))
        for goos, goarch in formula.TARGETS:
            self.assertIn("%s/%s" % (goos, goarch), built)

    def test_both_build_through_dist_sh_and_neither_has_its_own_go_build(self):
        for path in (GO, RELEASE):
            text = read(path)
            self.assertTrue("./dev/dist.sh" in text, "%s does not run dev/dist.sh" % path)
            self.assertFalse(re.search(r"\bgo build\b", text), "%s runs go build itself" % path)

    def test_go_yml_keeps_only_masters_builds_for_thirty_days(self):
        dist = jobs(read(GO))["dist"]
        self.assertIn("if: github.ref == 'refs/heads/master'", dist)
        self.assertIn("retention-days: 30", dist)


class TheRelease(unittest.TestCase):
    def setUp(self):
        self.text = read(RELEASE)
        self.jobs = jobs(self.text)

    def test_a_v_tag_and_nothing_else_starts_it(self):
        self.assertRegex(header(self.text), r"\non:\n  push:\n    tags: \['v\*'\]\n")
        self.assertNotIn("branches", header(self.text))

    def test_the_tag_is_checked_before_anything_is_built(self):
        self.assertIn("./dev/release-check.sh", self.jobs["check"])
        self.assertRegex(self.jobs["build"], re.compile(r"^    needs: check$", re.M))
        self.assertRegex(self.jobs["release"], re.compile(r"^    needs: \[check, build\]$", re.M))

    def test_the_check_runs_what_ci_runs_before_anything_is_built(self):
        # go.yml runs on the same push, but in parallel, and nothing else
        # would stop a tag on a commit whose suite fails. So the check is
        # go.yml's build and public-tree jobs, not only vet and go test.
        check = self.jobs["check"]
        for step in ('test -z "$(gofmt -l .)"', "go vet ./...", "go test ./...", "./dev/build-go.sh",
                     "python3 -m unittest discover -s tests -t tests", "./dev/check-public-tree.sh"):
            self.assertIn(step, check)
        # The Python suite's front tests ask bin/antler's __guard.
        self.assertLess(check.index("./dev/build-go.sh"), check.index("python3 -m unittest"))

    def test_a_tag_whose_commit_is_not_on_master_is_refused(self):
        check = self.jobs["check"]
        # A tag from a branch nobody merged is refused before the suite runs;
        # finding master's history needs all of it, not the one commit a
        # checkout fetches by default.
        self.assertRegex(check, r"- uses: actions/checkout@v\d+\n        with:\n(          .*\n)*          fetch-depth: 0\n")
        ancestry = check.index("git merge-base --is-ancestor HEAD origin/master")
        self.assertLess(ancestry, check.index("go test ./..."))
        self.assertIn("exit 1", check[ancestry:check.index("\n      - ", ancestry)])

    def test_a_checkout_that_pushes_nothing_keeps_no_token(self):
        # actions/checkout leaves its token in .git/config unless told not
        # to, for every script the job runs after it -- the test suite
        # included. Only the tap job pushes, with its own token.
        for job, body in self.jobs.items():
            steps = re.findall(r"uses: actions/checkout@v\d+\n((?:        .*\n|\n)*?)(?=      - |\Z)", body + "\n")
            for step in steps:
                if "git push" in body:
                    continue
                self.assertIn("persist-credentials: false", step, "the %s job's checkout keeps its token" % job)
            if job in ("check", "build", "release"):
                self.assertTrue(steps, "no checkout found in %s; the workflow's shape changed" % job)

    def test_only_the_job_that_publishes_may_write_to_this_repository(self):
        self.assertRegex(header(self.text), r"\npermissions:\n  contents: read\n")
        writers = [j for j, body in self.jobs.items() if "contents: write" in body]
        self.assertEqual(writers, ["release"])
        # gh reads GH_TOKEN from its step's environment; a checkout that
        # persisted the write token would leave it in .git/config for every
        # script the job runs after it.
        self.assertRegex(self.jobs["release"],
                         r"- uses: actions/checkout@v\d+\n        with:\n          persist-credentials: false\n")
        code = [l for l in header(self.text).splitlines() if not l.lstrip().startswith("#")]
        self.assertFalse([l for l in code if "write" in l], code)

    def test_the_release_carries_the_archives_their_sums_the_formula_and_the_notes(self):
        body = self.jobs["release"]
        self.assertIn("./dev/checksums.sh dist", body)
        self.assertIn("dev/gen-formula.py", body)
        self.assertIn("dev/release-notes.py", body)
        create = re.search(r"gh release create .*?(?<!\\)\n", body, re.S).group(0)
        for asset in ("dist/antler_*", "dist/SHA256SUMS", "dist/antler.rb", "--notes-file"):
            self.assertIn(asset, create)

    def test_only_the_public_repository_publishes_and_elsewhere_the_run_says_why(self):
        # The workflow is developed in a private repository before it reaches
        # the public one. A v* tag pushed there would otherwise publish a
        # release whose formula names the private repository -- and, with a
        # TAP_TOKEN set, commit that formula to the public tap.
        public = "github.repository == '%s'" % PUBLIC
        for job in ("release", "tap"):
            self.assertRegex(self.jobs[job], re.compile(r"^    if: %s$" % re.escape(public), re.M),
                             "the %s job runs in any repository" % job)
        # Skipping a job writes no log of its own, so check says it.
        notice = re.search(r"- name: [^\n]*\n        if: github\.repository != '%s'\n(.*?)(?=\n      - |\Z)"
                           % re.escape(PUBLIC), self.jobs["check"], re.S)
        self.assertIsNotNone(notice, "check does not say why nothing is published elsewhere")
        self.assertIn("::notice", notice.group(1))
        self.assertIn("nothing was published", notice.group(1))
        # One spelling: the formula's default and the workflow's condition.
        formula = _load("gen_formula", os.path.join(ROOT, "dev", "gen-formula.py"))
        self.assertEqual(formula.DEFAULT_REPO, PUBLIC)

    def test_the_tap_is_written_only_with_its_own_token_and_says_when_it_is_not(self):
        body = self.jobs["tap"]
        self.assertIn("secrets.TAP_TOKEN", body)
        self.assertIn("was not updated", body)
        self.assertNotIn("github.token", body)
        # Secrets cannot be read in an if:, so a step's output carries
        # whether the token is there.
        for cond in re.findall(r"if: (.*)", body):
            self.assertNotIn("secrets", cond)


class Pinning(unittest.TestCase):
    def test_actions_are_first_party_on_a_major_tag_or_pinned_by_commit(self):
        for name in sorted(os.listdir(WORKFLOWS)):
            for ref in re.findall(r"uses: (\S+)", read(os.path.join(WORKFLOWS, name))):
                action, _, version = ref.partition("@")
                if action.startswith("actions/"):
                    self.assertRegex(version, r"^v\d+$", "%s: %s" % (name, ref))
                else:
                    self.assertRegex(version, r"^[0-9a-f]{40}$",
                                     "%s: a third-party action is pinned by commit: %s" % (name, ref))


class ThePublicRepositorysGuards(unittest.TestCase):
    """go.yml's antler-guards job, which runs only in the public repository:
    nothing exercises it before that repository exists, so what can be held
    offline is held here."""

    def setUp(self):
        self.job = jobs(read(GO))["antler-guards"]

    def test_it_runs_only_in_the_public_repository(self):
        self.assertIn("if: github.repository == '%s'" % PUBLIC, self.job)

    def test_the_checkout_holds_every_commit_and_tag(self):
        # By default a checkout is the tip commit and no tags, and the scan
        # then read one commit of the push.
        checkout = re.search(r"- uses: actions/checkout@v\d+\n((?:        .*\n)*)", self.job)
        self.assertIsNotNone(checkout, self.job)
        self.assertIn("fetch-depth: 0", checkout.group(1))
        self.assertIn("fetch-tags: true", checkout.group(1))

    def test_guard_3_fetches_the_notes_and_reads_every_commit(self):
        scan = self.job[self.job.index("ANTLER_PUBLIC_TERMS"):]
        self.assertIn("refs/notes/*:refs/notes/*", scan)
        self.assertLess(scan.index("refs/notes/*"), scan.index("./dev/term-scan.sh"))
        self.assertRegex(scan, r"\./dev/term-scan\.sh [^\n]*--commits \. ")
        self.assertNotIn("--range", scan)

    def test_an_empty_term_list_or_roster_fails_the_job(self):
        # An empty list passes every tree, and a scan without the roster
        # looks for no login: neither is a pass.
        scan = self.job[self.job.index("ANTLER_PUBLIC_TERMS"):]
        for var in ("TERMS", "ROSTER"):
            m = re.search(r'if \[ -z "\$%s" \]; then\n((?:\s+.*\n)*?)\s+fi\n' % var, scan)
            self.assertIsNotNone(m, "no refusal of an empty %s:\n%s" % (var, scan))
            self.assertIn("exit 1", m.group(1))


if __name__ == "__main__":
    unittest.main()
