Read this when the question is whether a build is green, why it failed, whether a job is enabled or what parameters it takes, or when the user asks you to rebuild, run or abort one.

# CI

Reach for `antler ci` to answer "is the build green", "why did it fail" and "is
that job enabled" instead of asking the user to open the CI server. It needs a
`ci` role, filled by Jenkins or by GitHub Actions (a second `github` source); with
none, `antler pr checks <id>` still answers "is this pull request green" from what
the code host stores (references/pull-requests.md).

```sh
antler ci jobs                      # the configured folders: disabled jobs shown; --disabled adds orphaned branch jobs
antler ci builds --pr 854 --repo repo-one   # also --branch, --commit, --key; or a job path
antler ci build <job path>#3        # result, stages, the failing step's log tail, failing tests
antler ci log <job path>#3 --tail 100       # the failing step's log; --full is the whole console, capped by --max-chars (keeps the end)
antler ci params <job path>         # the parameters a job defines: type, default, choices
antler ci rebuild <job path>#3 --dry-run   # WRITE: re-queue #3 with its exact parameters; only when asked
antler ci run <job path> --param VERSION=2.4.1 --dry-run   # WRITE: start a job with chosen parameters; only when asked
antler ci abort <job path>#12 --dry-run    # WRITE: stop a running build; only when asked
```

It writes exactly three things, all listed under SKILL.md's "Write commands" and
all only when the user asked: `ci rebuild` re-queues a build with the parameters
it ran with, `ci run` starts a job with parameters the user chose (`--param
NAME=VALUE`, repeatable; `--from <n>` starts from build n's values instead of the
job's defaults), and `ci abort` stops a running one.

- `ci rebuild <job>#<n>` refuses by name any parameter it cannot send back
  unchanged (a password, a file, credentials, a run, or an unknown type).
- `ci run <job>` resolves every parameter the job defines — the value given,
  else build `--from <n>`'s, else the job's default — and lists them all in the
  confirmation; it refuses by name an unknown name, a bad boolean or choice, and
  any parameter of a type it cannot send. Read `ci params` before a run, and pass
  only the values the user gave you: the confirmation shows every parameter the
  run sends, defaults included, so read it back to them.
- `ci abort <job>#<n>` stops a running build and refuses one that is not running.
- Replay, and enabling or disabling a job, are not offered, so ask the user to do
  those.

On GitHub Actions a rebuild re-runs the run (it sends no parameters), an abort
cancels the run, and a run dispatches a workflow on a branch, so it needs the
four-segment `owner/repo/workflow/branch` path; `ci params` reads the workflow's
dispatch inputs.

Reading the answers:

- A build that is `running` has no result yet, and a PR whose newest build is for
  an older commit reads `stale`, not green.
- `--limit` bounds the builds read per job (a `--commit` or `--key` search is one
  request per project).
- A tailed `ci log` is not capped by `--max-chars`; `--full` is. `--full` also reads
  at most the first 64 MiB of a log, and ends with `[... the log continues ...]`
  (`"truncated": true` in `--json`) when that cut it: what it printed last is then
  not the log's end.
- A CI log, like an attachment download, runs as long as data keeps arriving and
  fails with `the transfer stalled` only after 30 seconds of silence.
