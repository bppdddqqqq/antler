---
name: antler
description: Read and write tickets, pull requests, diffs, comments, CI builds and wiki pages through the `antler` CLI, for whichever Jira, Confluence, Bitbucket, GitHub, GitLab and Jenkins (or GitHub Actions) sources this machine has configured. Use whenever a ticket key appears, and for what a ticket requires, a spec or plan from one, my tickets, what changed since I last looked, pull requests and their reviews, builds, internal docs and runbooks, and before any PR or ticket write. ALSO use it when any other skill needs a ticket, a PR, a diff or a comment thread: an Atlassian Cloud MCP cannot see an on-prem Data Center server, so `antler` is the route, not asking the user to paste. Trigger on "what does <KEY> say", "read the ticket", "generate a spec for", "acceptance criteria", "my tickets", "what's assigned to me", "what changed since I last looked", "anything new", "open PRs", "draft PRs", "who approved", "is it approved", "can it merge", "does it have conflicts", "approve the PR", "request changes", "merge the PR", "what did the reviewers say", "review comments", "unresolved comments", "comment on line", "reply to the comment", "create a ticket", "file a bug", "open a PR", "raise a pull request", "move the ticket to", "transition", "assign it to me", "resolve the comment", "decline the PR", "is the build green", "list branches", "search Confluence", or any JQL/CQL intent.
---

# `antler` — one CLI for the tracker, the code host, the CI server and the wiki

`antler` (on PATH) reaches whichever Jira, Confluence, Bitbucket, GitHub, GitLab
and Jenkins or GitHub Actions sources this machine has configured, on-premises
Data Center servers included. It reads each credential from its own vault per
call and authenticates for you, which is also what gets past the SSO challenge
that blocks an ordinary HTTP client against an on-prem server. **Never print,
echo or interpolate a token, never read the credential store yourself, and never
build your own `curl` against these hosts.**

**Which sources exist is configuration, not knowledge you should assume.** Run
this first when you do not already know:

```sh
antler context          # which organisation and project resolved, and why; a config line names the project config in play
antler context --list   # every source, organisation and project, and the file it came from
antler profile list     # the installed organisation profiles -- nothing is built in
antler pack list        # the installed packs of profiles and skills, and whether a git one is behind
```

The organisation names its own facts — hosts, project keys, remembered repos,
branch conventions, what must never reach a shared server. Those live in that
organisation's own skill (`plugins/org-<name>/skills/org-<name>/`), not here:
**this skill is the tool; that one is the place.** An `extends` line in `antler
context` names the organisations this one inherits from (a role marked `(from
<org>)` is inherited); company policy lives in the parent's skill, not repeated in
the child's, so where organisation skills are not loaded for you as plugins, read
`plugins/org-<parent>/skills/org-<parent>/` for every organisation on that line as
well as your own.

## The rest of this skill, read when you need it

This file is what you need on every use. The rest is in `references/`, beside
it; open a file when the task is its subject.

| File | Read it when |
|---|---|
| `references/commands.md` | you need a command's exact line or flags, what `--json`/`--json-raw` carry, which repos a command covers, or how the MCP read tools resolve |
| `references/pull-requests.md` | you review, comment on a line, open, edit, merge or chase a PR: drafts, approvals, checks, the diff and its cap, threads, reviewers |
| `references/issues.md` | you read a ticket for a spec, fetch its attachments, or move, link, file or edit one: transitions, required fields |
| `references/hosts.md` | a role is GitLab or GitHub, or a command was refused by name on one host; Bitbucket and Cloud specifics; Jira boards |
| `references/ci.md` | the question is a build, a job or its parameters, or you are asked to rebuild, run or abort one |
| `references/wiki.md` | you search or read Confluence or a GitLab wiki |
| `references/writes.md` | before your first write in a session, and whenever a write is refused, queued or answered unexpectedly: every rule of the queue and the guard in full |
| `references/setup.md` | the person has no workspace or wants a server connected, a credential is the problem, or a project binds several organisations |
| `references/troubleshooting.md` | a command fails, exits non-zero, runs long, or warns on stderr |

## In Claude Code: tools first, the shell second

Where the antler plugin is loaded, reach antler through its tools:

- **A read** is a `mcp__plugin_antler_antler__antler_<command>` tool
  (`antler_issue`, `antler_pr`, `antler_pr_diff`, `antler_issue_query`, ...).
  Its input schema is the command's arguments; you never need `--help` to call
  one. Every tool there is a read, and it **answers for the session's starting
  directory**: when you work anywhere else (a subagent in another worktree or
  clone, or after a `cd`), pass `for: "<project or organisation>"` on every call,
  or run the read as `antler ...` in Bash, which resolves from the shell's own
  directory. Run it in Bash too when the tool refuses a flag you need.
- **A write** is a `mcp__antler__<group>_<verb>` tool (`pr_comment`,
  `issue_transition`, ...): the call queues it for the user and returns at
  once. Six are loaded from the start; load any other with ToolSearch
  (`select:mcp__antler__pr_merge`) and read its arguments from the schema. Writes
  that must not happen apart go together to `mcp__antler__request_writes`; one
  you queued by mistake goes back with `mcp__antler__queue_remove`. See "Write
  commands" below.
- **`antler <command> --help`** is for the commands no tool serves (`auth`,
  `--follow`, the local bookkeeping that is not a write tool), or for a machine
  where these tools are absent. Do not run it to learn a tool's arguments.

Where no tool serves you, the command lines in `references/commands.md` are the
same commands.

## When another skill needs a ticket or a pull request

If you are following a process skill — forging an issue into a fix, reviewing a
pull request, writing a spec — and it tells you to fetch through an MCP tool:
**an Atlassian *Cloud* MCP cannot see a *Data Center* server.** Against an
on-prem Jira or Confluence it will fail, return nothing, or answer about a
different instance entirely. `antler context` says which kind each source is; if
it is on-prem, `antler` is the route. The same holds for a code host: `antler pr`,
`antler pr diff` and `antler pr comments` read Bitbucket Data Center, GitHub and
GitLab directly. **Do not fall back to asking the user to paste a ticket without
trying `antler` first.**

## Addressing: roles, refs and `--for`

**A source is addressed by ROLE** — `issues`, `code`, `wiki`, `ci` — never by
host, and one source can fill more than one: a GitLab project is the container
for issues, code and a wiki at once. Run `antler context` before assuming which
kind answers a command: a tracker that is GitLab or GitHub rather than Jira cannot
do several things Jira can, and each refuses by name rather than guessing
(`references/hosts.md`). Do not work around a refusal; use what it points at.

**Entities are named by a ref**, and a ref says which source it came from:
`acme-jira:ACME-355`, `acme-bitbucket:PROJ/acme-web#823`,
`widget-gitlab:group/sub/project!42`. The part before the colon is the source
name, never the kind, because a kind cannot say which server answered. The bare
forms still work -- a ticket key, `<repo>/<pr-id>`, or a bare PR id -- so you
only need a ref when you have one to paste.

**`--for <project or organisation>`** (the `for` argument on a tool) picks what a
command resolves against instead of the current directory.

**When a project binds several organisations** (`antler context` prints a `bound`
line), the one marked `(primary)` answers every unqualified command and takes
every write. A bare key two of them could claim is refused with every candidate
ref listed: pass the one the user meant, and **never guess** — ask. A write to
anything but the primary needs a ref or `--for`, and prints a `target:` line
naming the server it reaches; read it, and stop if it is not the one the user
asked for. `--all-orgs` reads across on `issues`, `mine`, `pr list` and `log`.
Details: `references/setup.md`.

## Reading

| Intent | Command |
|---|---|
| What is assigned to me | `antler mine` (`--all`, `--status`, `--project`) |
| Read a ticket | `antler issue PROJ-355` (description + acceptance criteria; `--field <name>` for any other) |
| Decisions on a ticket / its history | `antler issue comments PROJ-355 -n 10` / `antler issue history PROJ-355` |
| A screenshot or attached log | `antler issue attachment-get PROJ-355 --all`, then read the files it prints |
| Search issues | `antler issue query "<query>"` — the tracker's own language: JQL, GLQL or GitHub search |
| A project or sprint | `antler issues` (`--sprint`, `--assignee <login>`, `--sort`) |
| Open PRs, drafts, mine | `antler pr list` (`--state draft`, `--mine`, `--repo <slug>`) |
| One PR: approvals, mergeability, checks | `antler pr 823` |
| Its code | `antler pr diff 823` (summary) / `--full` / `--file <path>` |
| What reviewers said | `antler pr comments 823 --unresolved` |
| What happened on a PR since I looked | `antler pr activity 823 --since <cursor>` |
| Is it green | `antler pr checks 823`; with a `ci` role, `antler ci builds --pr 823 --repo <repo>` |
| Wiki | `antler cql "<text>"` / `antler page <id>` |
| Where things stand / what changed / one entity | `antler status` / `antler log` / `antler show <ref>` |

- **Start narrow**: `antler issue <KEY>` first, then its comments for anything
  non-trivial — scope changes and UX decisions usually land there. State what a
  ticket **says** separately from what you **infer**; an `(empty)` acceptance
  criteria section means nobody filled it in, so say so rather than inventing them.
- **Output size**: bodies are cut at 6000 characters by default, marked `...
  [+N chars]`; `--max-chars 1500` for a gist, `0` for no limit. `--json` is always
  complete; prefer the formatted output, and `--json-raw` only when `--json`'s
  model lacks a field.
- **Attachments are reads**: `issue attachment-get` and `page attachment-get`
  download into antler's own temp folder (never the working directory) and print
  the paths. When a ticket's meaning depends on a screenshot, fetch it rather than
  guessing.
- **"Anything new?" is `antler log`**, not `mine` plus `pr list`. The
  `NEW`/`UPD`/blank badges on a list are the **user's** state, not yours: your
  reads mark nothing, so never describe a blank row as one you have reviewed.
- **A diff can be cut short**: `(TRUNCATED)`, or `.truncated` under `--json`,
  means files or lines are missing (`references/pull-requests.md`).
- **`mergeable=`** is `true`, `false` or `unknown`: grep for `true`, never against
  `false`.
- **Never run `pr activity --follow` in the foreground**: it does not return until
  the pull request is merged or declined.
- **A non-zero exit is a failure**, even when something printed: read the exit
  code (`references/troubleshooting.md`).

## Write commands

`antler` writes only through the commands below. They act on hosts shared with
the whole team, so they carry rails. This table is the server writes:

| Command | Does |
|---|---|
| `antler pr create` | opens a PR from a branch |
| `antler pr edit <id>` | retitles an open PR, sets its description, adds or removes reviewers, publishes a draft (`--ready`) |
| `antler pr approve <id>` | sets **your** status to APPROVED |
| `antler pr needs-work <id>` | sets **your** status to NEEDS_WORK |
| `antler pr unapprove <id>` | clears **your** status |
| `antler pr merge <id>` | merges, only if the server says it can (`--method` per host: `references/hosts.md`) |
| `antler pr decline` / `pr reopen` | closes / restores a PR |
| `antler pr comment <id>` | posts a comment others will be notified about |
| `antler comment resolve` / `antler comment unresolve` | settles or reopens a review thread |
| `antler comment edit <pr> <commentId>` | rewrites a comment **you** posted; Bitbucket only |
| `antler issue create` | files a real ticket |
| `antler issue edit` | changes fields on a real ticket (`--labels` replaces the whole list) |
| `antler issue transition <KEY> [name]` | moves an issue; **no name = read-only list** |
| `antler issue comment <KEY>` | comments on an issue |
| `antler issue link A B` | links two issues; **A is the outward side**; `--types` lists types read-only |
| `antler issue assign <KEY>` | changes the assignee |
| `antler issue watch` / `antler issue unwatch` | adds/removes a watcher (default: you) |
| `antler issue vote` / `antler issue unvote` | casts or withdraws your vote |
| `antler issue attach <KEY> <file>...` | uploads files onto a ticket, 100 MB at most in all (Jira; GitLab as an upload plus a note); refused on GitHub |
| `antler pr watch` / `antler pr unwatch` | follows/unfollows a PR |
| `antler ci rebuild <job>#<n>` | re-queues a build with the exact parameters build `<n>` ran with |
| `antler ci run <job>` | starts a job with every parameter resolved and listed in the confirmation |
| `antler ci abort <job>#<n>` | stops a running build |

That table is exhaustive for the **server**: 23 rows naming 28 commands, five of
them covering two verbs each (`decline`/`reopen`, `resolve`/`unresolve`,
`watch`/`unwatch` twice, `vote`/`unvote`). Twenty-six commands also write, but
only to local disk, never to a server. All but seven take no confirmation and no
`--yes`; the seven — `antler pack add`, `pack update`, `pack remove`, `setup add`,
`setup edit`, `setup remove` and `setup default` — go through the same gate as a
server write, and you never pass `--yes` for them without first showing the person
the summary `--dry-run` prints. Where the queue is on, every row but `antler auth`
and `log --seen` is queued for the person like a server write:

| Command | Does |
|---|---|
| `antler log watch <ref>` / `antler log unwatch <ref>` | pins / unpins an issue or PR in `antler log`'s scope |
| `antler log ping <ref>` / `antler log unping <ref>` | records / clears an out-of-band chase — safe to run |
| `antler log --seen` | marks everything in scope as seen — **never run this** |
| `antler fields export -o <path>` | writes this deployment's custom-field map to a file — safe to run |
| `antler fields import <path>` | installs a field mapping, replacing the old one — only when asked |
| `antler auth add <source>` / `antler auth remove <source>` | stores (prompting) / deletes a credential in the vault |
| `antler auth setup` / `antler auth migrate` | prompts for missing credentials / copies OS-store ones into the vault |
| `antler auth export -o <path>` / `antler auth import <path>` | a passphrase-wrapped copy of the vault, out / back in |
| `antler profile import <file>...` / `antler profile remove <name>` | installs / deletes an organisation profile — only when asked |
| `antler pack add <git-url-or-archive>` / `antler pack update [name]` / `antler pack remove <name>` | installs, updates, removes a pack of profiles and skills — asks first; only when asked |
| `antler setup add <name>` / `antler setup edit <name>` / `antler setup remove <name>` / `antler setup default <name>` | writes, rewrites, deletes a workspace profile, or sets the default — asks first; only when asked |
| `antler config set <key> <value>` / `antler config unset <key>` | edits `~/.config/antler/config.json` — only when asked |
| `antler skill emit --org <name>` | prints an organisation's skill from its profile; writes only with `-o` — safe to run |
| `antler __snapshot` | the write queue's own copies of a queued write's files — **never run it** |

What each local write changes: `references/writes.md`.

### The rule

**Never pass `--yes` unless the user asked for *that specific action* in this
conversation.** `--yes` skips the confirmation prompt, and because you are not a
terminal a write without it is refused outright: that refusal is the safety net,
not an obstacle to route around. When you are exploring, use `--dry-run`: it prints
the exact request and sends nothing. Approving, merging and filing tickets are the
user's decisions, not yours to infer from context.

- **Where the antler-queue mod is on** (an interactive Claude Code session), run
  the write — or call its write tool — **without `--yes` and without asking in
  chat first.** An answer starting `QUEUED — NOT SENT (antler write #<n>)` means
  the queue is the user's approval: do not ask again, do not retry. A sent write's
  `→` line is antler's result, so do not read it back to check; read one back only
  when your next step needs something that line does not show (after `pr edit`,
  its reviewers). A sent write wakes nobody unless it carries `then`, and a
  plain `antler …` line cannot carry it: **when your next step hangs on the
  outcome** -- a new ticket's key, the run a `ci run` starts, a build to catch
  before it ends -- queue it with its write tool (`mcp__antler__<group>_<verb>`,
  loaded with ToolSearch) or `request_writes`, and set `then`, or the outcome
  waits for the user's next message; a failure or denial always arrives as an
  `[antler-queue]` message. A write line must be a plain `antler …` line (no
  pipe, no `cd … &&`, no `$(…)`); a queued write is tied to the directory it was
  queued from, so do not remove that worktree until the outcome arrives. Chains,
  mistakes, files and subagents: `references/writes.md`.
- **Without a queue** (`refusing to write without confirmation`: the mod is off, a
  `-p` run, or another harness), name the write, wait for an explicit yes in chat,
  then pass `--yes`.
- **`no answer to a write ... It may have landed`**: do not run it again. Read the
  target back and resend only if it is not there (`references/troubleshooting.md`).
- **Never run `antler log --seen`.** Those marks are the user's record of what they
  have personally looked at; advancing them hides changes from a human who never
  saw them. Your own reads mark nothing, because `antler` advances a mark only when
  stdout is a terminal. If the user wants the list cleared, tell them to run it.
- **The `auth` verbs prompt for the secret**, with no `--token` flag and no
  environment variable: you cannot supply a credential, so ask the user to run
  them. `antler auth list` and `antler auth test` are reads and never print one.

### The guard and the queue are the person's

- The write guard approves `antler` reads, `--help` and `--dry-run` without a
  prompt; prefer a plain `antler` line (piped through `jq` or `head` at most).
  **A write fed to a shell** (`echo '…' | sh`, `bash <<< '…'`, `source <(…)`) is
  read as the write it feeds and asked about: it is no way around the prompt or
  the queue, so run it as a plain line.
- A call blocked with "antler's write guard could not run" means no `antler` here
  answers the guard, and every call naming `antler` is refused: tell the user, and
  do not respell the line to get past it. When the plugin and its `antler` differ in
  version, the person is told once per plugin version in a line you never see;
  you see the symptom (no tools, writes never queued, an unknown flag), so name it
  to them rather than working around it.
- **The `/antler-*` commands are the person's alone.** Never run, schedule, send
  or relay one (`/loop`, `SendMessage`, `tmux send-keys`, a scripted keystroke):
  keystrokes written into a terminal reach the queue as the person's own, and it
  cannot tell them apart. That includes `/antler-auto-approve`, which the person
  uses to have your writes sent when your turn ends: never ask to be put in it,
  and queue only what you would ask them to approve. Never run `/antler-orchestrator`, and never remove a
  review chain the orchestrator queued.

## Guardrails

- **Never run `antler tui`.** It is a full-screen terminal browser over these
  systems, a subcommand of `antler` itself, for a human at a keyboard: it takes
  over the terminal and waits for keystrokes that will never come, so running it
  hangs you until something kills the process. Everything it shows, `antler`
  gives you as text — use the `antler` command for that view instead. It can also
  write — comments, approvals, merges — so the stuck process is one that could
  change shared state if a keystroke ever landed. That is a second, independent
  reason never to launch it, on top of the first, not a replacement for it.
  `antler tui` refuses to start when stdin is not a terminal (`antler tui needs a
  terminal`); treat that as a backstop, not as permission — it cannot fire when a
  harness does hand you a terminal. It is not an MCP tool either.
- **Never run bare `antler setup`.** It is the first-run wizard: it asks questions
  at a terminal, refuses when stdin is not one, and is not an MCP tool. Set antler
  up for someone with `antler setup detect` and `antler setup add ... --dry-run`
  instead (`references/setup.md`), and leave the token to them.
- **Writes are opt-in and narrow.** The 28 commands in "Write commands" are the
  only server writes. Do not add more, and do not POST to these hosts by hand — a
  mistaken write is visible to the whole team; never hand-roll a
  `PUT /pull-requests/{id}`, which on Bitbucket clears every reviewer you omit.
- **Do not copy ticket or wiki content into a work repository.** It is internal
  material, and a work clone is pushed to a server other people read.
- **Never commit antler's own files to a work repository, with one exception.**
  You may commit `.antler.json` or `.antler/project.json` only when `antler
  context`, run inside that repository, prints `trace tracked` (a `trace` line
  saying `tracked`): the organisation's own profile has allowed it. Without that
  line, never — the toolchain must leave no trace on a shared server.
- **Your organisation's skill carries the rest.** Where the toolchain may and may
  not be mentioned, which repositories are in scope, and what must never reach a
  commit are facts about a place, not about this tool — see
  `plugins/org-<name>/skills/org-<name>/`, and read it before your first write
  anywhere.
