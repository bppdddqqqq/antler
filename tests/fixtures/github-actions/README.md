# GitHub Actions fixtures

Hand-written in GitHub's documented REST shape (the Actions endpoints of the
REST API, v3), then checked against github.com in 2.39.0 (2026-12-09/10): every
read, and a re-run, a dispatch and a cancel sent for real. Where the server
disagreed the adapter was fixed and a fixture added in the measured shape
(`job-log-steps.txt`); the rest are still hand-written, not recorded.

Owners and repositories are `octo-org`/`repo-one`; hosts end in `.invalid`.
Only the fields the `internal/ci/githubv3` adapter reads, plus a few around
them for shape, are present.

| File | Endpoint |
|---|---|
| `repo.json` | `GET /repos/{owner}/{repo}` |
| `workflows.json` | `GET /repos/{owner}/{repo}/actions/workflows` |
| `workflow-ci.json` | `GET /repos/{owner}/{repo}/actions/workflows/ci.yml` (active) |
| `workflow-disabled.json` | the same for a workflow disabled by hand |
| `branch-main.json` | `GET /repos/{owner}/{repo}/branches/main` |
| `runs-workflow.json` | `GET .../actions/workflows/ci.yml/runs`: a `push`, a `pull_request` and a `workflow_dispatch` run, one in progress, one `cancelled` |
| `run-completed.json` | `GET .../actions/runs/{run_id}` for a failed `push` run of `ci.yml` on `main` |
| `run-other-workflow.json` | the same for a run of `lint.yml` |
| `jobs.json` | `GET .../actions/runs/{run_id}/jobs`: one failed job with a failed step, one success, one skipped |
| `job-log-build.txt`, `job-log-test.txt` | `GET .../actions/jobs/{job_id}/logs` after its redirect: plain text with GitHub's timestamp prefix, `##[group]` markers and ANSI colour |
| `job-log-steps.txt` | a job's log in the shape measured on github.com (2026-12-09): `Set up job`'s opening with no `Run` line, one `##[group]Run` line per declared step, the failing step's `##[error]`, then `Post job cleanup.` |
| `job-399444497.json` | `GET .../actions/jobs/{job_id}`: the failed job of `jobs.json`, with its `run_id` |
| `job-399444600.json` | the same for a job of another run (`run_id` 30433660) |
| `jobs-page2.json` | the second page of `.../runs/{run_id}/jobs`: a cancelled job and one in progress |
| `pull-12.json` | `GET /repos/{owner}/{repo}/pulls/12`: a pull request from `feature/KEY-1-x` of the repository itself |
| `pull-13-fork.json` | `GET .../pulls/13`: a pull request from a fork's `main` (`someone/repo-one`) |
| `runs-pr.json` | `GET .../actions/runs?event=pull_request`: `pull_request` runs of `ci.yml` and `lint.yml` for pull request 12, a fork's run on `main` with an empty `pull_requests`, and a `pull_request_target` run |
| `runs-branch-main.json` | `GET .../actions/runs?branch=main`: `push` runs of two workflows, a fork's `pull_request` run, a `pull_request_target` run, and a run whose head repository is a fork |
| `runs-repo.json` | `GET .../actions/runs`: runs of `main` and `dev` by several events, a `pull_request` run, and a fork's run |
| `branches.json` | `GET /repos/{owner}/{repo}/branches` |
| `contents-ci.json` | `GET /repos/{owner}/{repo}/contents/.github/workflows/ci.yml`: `workflow-dispatch.yml`, base64 wrapped at 60 characters |
| `workflow-dispatch.yml` | a workflow file whose `workflow_dispatch` inputs cover string, boolean, choice, a required string with no default, number, environment, a default `1.10` and a default `${{ github.ref }}` |
| `workflow-on-list.yml` | `on: [push, workflow_dispatch]` |
| `workflow-no-dispatch.yml` | a workflow with no `workflow_dispatch` trigger |
| `workflow-anchor.yml` | an anchor and an alias under `on` |
