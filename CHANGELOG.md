# Changelog

What changed between versions, written for whoever reads antler's output with
a program. **A change to what `--json` or `--json-raw` emits is called out under
its own heading in every entry**, because a consumer reading a field that moved
does not fail: it reads nothing, and carries on.

`--json` documents do not carry a version. A consumer that depends on a shape
should check `antler --version` -- the first line, `antler <x.y.z> (...)` --
against this file, rather than infer the shape from the document.

`--json-raw` is the server's own payload, or the document a command assembled
from several (see `docs/antler.md`), and changes only when a command's requests
do.

## Unreleased

`antler context --export <file>` writes what `antler context` shows to a new
file for another device: the project's organisations, their repositories and
**their tokens, not encrypted**. It runs only at a terminal, and no other command writes a token in
the clear.

### For programs built on `pkg/`

`transport.Options.RoundTripper` lets a program make the connections itself,
under the same credential, redirect and retry rules. `transport.CauseOf` says
why a request got no answer. `pkg/transfer` reads the file `context --export`
writes, which also lists each organisation's issue projects.

A program built with the tag `antler_carried` makes every connection through that
`RoundTripper`, and links neither `net/http` nor any `crypto` package: no
encryption it does not use. There `pkg/transport/web` stands in for `net/http`,
and answers cannot be recorded or replayed, nor files uploaded. Without the tag
`web`'s types are `net/http`'s own, and nothing changes.

`wiki.Page.Blocks` is a Confluence page as structure (`markup.HTMLToBlocks`):
headings, lists, tables, code, callouts, links and images, an unknown macro by
its name. `pkg/client` now holds what the command line kept to itself: the link
between a pull request and its ticket (`PRIssueKeys`, `PRMentionsIssue`) and the
board as `antler board show` assembles it (`ReadBoard`, `PickSprint`). `pkg/setup`,
once `internal/setup`, detects a server and builds a profile.

`forge.HeadGuard` merges or reviews only the commit the caller read, on all
three code hosts. `forge.VerdictReader` answers who approved on GitHub and
GitLab. `tracker.Doc.Source` is a text as its server stores it, for an editor;
`tracker.NewestCommenter` reads the end of a long conversation on GitHub and
GitLab. `tracker.BoardPlanWriter` reads a Jira board's backlog and coming
sprints, ranks issues and moves them between the two; its writes, and the
answers GitLab's head check depends on, are built from documentation and not
yet measured on a live server. No `--json` or `--json-raw` shape changed.

## 2.40.0

### Auto-approve in the write queue

`/antler-auto-approve on|off|bypass`, in an interactive Claude Code session.
`on`: when the agent's turn ends, auto mode's classifier judges each queued
write, what it allows is sent, and the rest waits for you with the reason; it
needs auto mode. `bypass`: everything queued is sent without asking. Each
automatic round is announced and wakes the agent. Off by default; the plugin
settings `autoApprove` and `autoApproveSeconds` set the start of a session, and
`bypass` is only ever typed. See `docs/write-queue.md`. No `--json` or
`--json-raw` shape changed.

## 2.39.1

### Nix

The repository is a flake. `nix build github:bppdddqqqq/antler` builds
`antler` from source, runs the Go suite as its check, and installs the
binary, its shell completions, the example profiles `antler setup` offers and
the Claude Code plugin's tree at `share/antler`, whose `bin/antler` runs the
package's own build. `overlays.default` adds `pkgs.antler`. It is initial
support: there is no NixOS or Home Manager module yet, and configuration stays
with `antler setup`. No `--json` or `--json-raw` shape changed.

### GitHub Actions, measured live

The `ci` role on GitHub Actions was measured against github.com for the first
time: every read, and `ci run` (on a branch with `/` in its name too), `ci
rebuild` and `ci abort` sent for real. What differed from the documented
responses it was built from is fixed, and it moves from Experimental to Beta:
`antler setup` offers it as "GitHub Actions".

- **The failing step's log is the step's.** `ci build` and the default `ci log`
  of a failed run printed the whole job's log as "the failing step", so the
  post-job cleanup pushed the error out of the 40-line tail. They now cut the
  step's part out of the job's log, and stop after the last `##[error]` line
  when the steps cannot be paired with the log.
- **`ci jobs` shows each workflow's newest run.** It showed `-` for every
  workflow. That costs one more request per listing, not per workflow.
- **GitHub's own workflows** (Dependabot's, listed as `dynamic/...`) are no
  longer marked buildable, and `ci params` and `ci run` refuse one by name
  rather than saying `no such job`.
- **A job still running shows how long it has run** in `ci build`, not `0s`.
- **`ci abort` can be sent through the plugin's queue.** Its confirmation said
  how long the build had been running, which is never the same twice, and the
  queue sends a write only when its dry run made again reads exactly as the one
  approved: every approval sent the abort back to wait. It now says when the
  build started. This applies to Jenkins too.
- **`ci log` of a running GitHub build says the log is not there yet.** GitHub
  serves a job's log only once the job has finished, and the log printed
  nothing.
- **`ci jobs` of a repository with no workflows** says `(no jobs)` instead of
  listing the repository itself as a row.
- **`ci run`'s confirmation links the workflow file at the branch it runs on**,
  the file its inputs were read from, not the default branch's.

### A queued write says how to be woken by its outcome

A write queued as a plain `antler` line cannot carry `then`, so its sent
outcome reaches the agent only with the person's next message. Its `QUEUED`
answer now says so, and how to take it back and queue it through its write
tool with `then`. And a write the person approved that went back to wait,
because its dry run changed before the send, is now told to the agent at once,
with what it reads now; before, only the person saw it. No `--json` or
`--json-raw` shape changed.

#### `--json` and `--json-raw`

- A GitHub stage's `failedStepId` is now `<job id>:<step number>` when a step
  failed (it was the job id alone), and `--step` takes it. A Jenkins
  `failedStepId` is unchanged.
- `ci jobs --json` on GitHub carries `last`, the newest run, as Jenkins' does.
  A dynamic workflow's `buildable` is `false`.
- A running GitHub stage's `durationMs` is the time since it started.
- `--json-raw` on GitHub Actions was the normalised document. It is now
  GitHub's own: the workflow listing's first page for `ci jobs`, the run
  listing's first page for `ci builds`, and the run for `ci build` and `ci log`.

## 2.38.1

### The TUI shows an approve when you go back

A write in `antler tui` now also forgets the Overview's own reads (Needs you
and My work) and the pull request's activity. Before, approving a pull request
opened from the Overview and going back still listed it under Needs you with
its old approval count until the refetch timer or `r`; a create, an assign and
a new issue left My work just as stale. No `--json` or `--json-raw` shape
changed.

### A pull request's Diff and Comments rows preview

On a pull request's own screen in `antler tui`, the pane beside the Diff row
lists the changed files with their counts, and beside the Comments row the
threads; both were empty. `Tab` does not go into either preview: Enter opens
the screen it previews. No `--json` or `--json-raw` shape changed.

## 2.38.0

### Setup connects CI

`antler setup` connects Jenkins or GitHub Actions as a workspace's `ci` role,
so `antler ci` works straight after setup without editing a profile by hand:
in the wizard, in `setup add` and `setup edit`, and in the menu's Edit.

- The wizard asks "What runs your builds?" after "What do you use?", and the
  first question now says so. Jenkins alone is a workspace of its own.
- Jenkins: setup recognises a Jenkins at its address without signing in,
  asks for your Jenkins user id and an API token, signs in with them, and
  offers the folders at the server's root to list. The mapping from a
  repository to its builds, `jenkins.repos`, stays a hand edit, and setup
  keeps it through every edit; dropping Jenkins says that it goes too.
- GitHub Actions (experimental) is offered beside GitHub and reads with the
  GitHub token. Setup names the permissions it needs before the token is
  asked for, and checks one repository's workflows with a token typed in that
  run.
- A workspace connects Jenkins or GitHub Actions, not both; switching is
  refused until the one it has is dropped.

`antler setup add` and `antler setup edit` gain `--jenkins <address>`,
`--actions` and `--jenkins-folder <folder>` (repeatable; on edit it replaces
the list, and `--jenkins-folder ''` empties it); `--drop` also takes `jenkins`
and `actions`.

### --json

`antler ci jobs --json`: a GitHub Organization or Bitbucket Team/Project folder
on Jenkins reports `kind` `folder`, where it reported `other`.

`antler setup detect <product> --json`: `product` now also takes `jenkins` and
`actions` (`actions` answers `unsupported` without a request: it reads with
GitHub's token), and `antler setup detect jenkins <address>` is new.

## 2.37.0

### The first public release

Antler is one command, `antler`, for the tools a software team works in:
Jira, Confluence, Bitbucket, GitLab, GitHub and Jenkins, on Data Center,
Cloud or SaaS. This is its first public release; the version number carries
on from the builds it was developed through, which were never published.

**`--json` baseline.** Every `--json` and `--json-raw` shape in this release is
the starting point; later entries name what moves from here.

**Roles, not hosts.** An organisation says which server fills each of four
roles -- `issues`, `code`, `wiki` and `ci` -- and every command addresses a
role, so `antler pr list` reads the same on Bitbucket, GitLab or GitHub. What
a server cannot do is refused by name, never approximated. Support tiers per
server and platform are in the README.

**Reading.**

- `antler status` and `antler log`: one overview of every role, and what
  changed since you last looked, including who each pull request waits on.
- Issues: `mine`, `issues` (by sprint or assignee), `issue` with its fields,
  comments, history, attachments and transitions, and JQL, GLQL or GitHub
  search through `issue query`. Custom fields resolve by name.
- Pull requests: `pr list`, `pr` with reviewers, approvals and mergeability,
  `pr diff` (one file with line numbers, or the whole diff), `pr comments`,
  `pr activity`, `pr commits` and `pr checks`; branches and repositories.
- Wiki: Confluence spaces, pages, CQL search and attachments, and a GitLab
  project's wiki.
- CI: Jenkins and GitHub Actions jobs, builds, parameters and logs.
- Cross-links between a ticket and the pull requests that name it.

**Writing, always behind one gate.** Comment (on a line or a range, with
replies), edit and resolve threads; approve, request changes, merge (with a
method on GitHub), decline, reopen, create and edit pull requests; create,
edit, transition, assign, link and attach to issues; rebuild, run and abort
CI builds. Every write shows what it will do and asks first, refuses without
a terminal unless given `--yes`, and takes `--dry-run` to print the exact
request and send nothing. `antler __write-commands` lists every command that
writes and how far it reaches.

**Setting up.** `antler setup` walks a first run from "What do you use?" to a
signed-in workspace, and its flag commands (`setup detect`, `setup add`,
`setup edit`) do the same for scripts and agents. Tokens live in an
encrypted vault, each bound to the host it was stored for and sent nowhere
else. Profiles, project configs and packs (an organisation's profiles and
skills, installed from git or an archive with `antler pack add`) make up the
configuration; `docs/getting-started.md` is the first read.
`examples/profiles/` holds a starting profile for GitHub, gitlab.com,
Atlassian Cloud and Jira/Confluence Data Center.

**The terminal browser.** `antler tui` browses issues, pull requests,
branches, builds, Jira boards and the wiki, with an overview, live diffs and
threaded review comments, and writes through the same gate, showing the
request before it is sent. `--read-only` writes nothing.

**For coding agents.** Antler is a Claude Code plugin: skills that teach an
agent when and how to use it, an MCP server serving every read command, a
write guard that asks before an agent's write goes out, and a write queue in
which the person approves each write. Other harnesses read `AGENTS.md`. The
PR review orchestrator ships as experimental, off until switched on.

**Upgrading from a build made before antler had its name.** Such builds were
never published. The vault key is read only as `antler-vault-key` in the OS
credential store; a key stored under the earlier name is not read, and the
vault refuses to open, saying so, rather than writing over it.
