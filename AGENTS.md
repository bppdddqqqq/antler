# AI instructions: the `antler` CLI

Harness-neutral version of `skills/antler/`, the tool tier of antler's agent
skills. Point any coding agent that is not Claude Code (Codex, Cursor, Copilot,
Gemini, Aider…) at this file — symlink it into the project or paste it into that
tool's rules file. Paths below are relative to the antler checkout this file
lives in. If that checkout has a `.claude/rules/` directory, its files are that
fork's own rules for agents: read them before your first commit or write.

**This file mirrors the TOOL tier only.** The skills are tiered:
`skills/antler/` is the tool and names no organisation,
`plugins/org-<name>/skills/org-<name>/` carries one organisation's facts (hosts,
credential services, project keys, repositories, what must never reach a shared
server), and the process skills — reviewing a pull request, responding to
review — are shared by every organisation. A harness that does not load skills
automatically should read `plugins/org-<name>/skills/org-<name>/SKILL.md` as
well as this file before its first read or write. Run `antler context` to learn
which organisation applies; an `extends` line there names the organisations this
one inherits from (a role marked `(from <org>)` is inherited), and you read the
organisation skill of **every organisation on that line** as well,
`plugins/org-<parent>/skills/org-<parent>/SKILL.md` for each: company policy is
written once, in the parent's skill. The examples below use placeholder keys and
repositories (`PROJ-355`, `acme-web`); the organisation's own skill says what
its real ones are.

Only this file is kept as a harness-neutral mirror, deliberately: one enumerated
write-command list in one place is what stops the count in the prose below going
stale in several. It carries what an agent needs on every use; the rest is in
the skill's references, which are plain files any harness can read.

## The rest, read when you need it

| File | Read it when |
|---|---|
| `skills/antler/references/commands.md` | you need a command's exact line or flags, what `--json`/`--json-raw` carry, which repos a command covers, or how the MCP read tools resolve |
| `skills/antler/references/pull-requests.md` | you review, comment on a line, open, edit, merge or chase a PR: drafts, approvals, checks, the diff and its cap, threads, reviewers |
| `skills/antler/references/issues.md` | you read a ticket for a spec, fetch its attachments, or move, link, file or edit one: transitions, required fields |
| `skills/antler/references/hosts.md` | a role is GitLab or GitHub, or a command was refused by name on one host; Bitbucket and Cloud specifics; Jira boards |
| `skills/antler/references/ci.md` | the question is a build, a job or its parameters, or you are asked to rebuild, run or abort one |
| `skills/antler/references/wiki.md` | you search or read Confluence or a GitLab wiki |
| `skills/antler/references/writes.md` | before your first write in a session, and whenever a write is refused or answered unexpectedly: the confirmation rule, the write set as data, the reference guard (its queue sections are Claude Code's) |
| `skills/antler/references/setup.md` | the person has no workspace or wants a server connected, a credential is the problem, or a project binds several organisations |
| `skills/antler/references/troubleshooting.md` | a command fails, exits non-zero, runs long, or warns on stderr |

Those files are written for Claude Code in places: its tool names
(`mcp__plugin_antler_antler__…`, `mcp__antler__…`) and its write queue do not
exist in your harness. Run the command lines instead, and follow the
confirmation rule below.

## What it is

`antler` is a CLI over whichever Jira, Confluence, Bitbucket, GitHub, GitLab and
Jenkins or GitHub Actions sources this machine is configured for, on-premises
Data Center servers included. Use it instead of a browser or a hand-rolled `curl`
whenever you need ticket, PR, branch, build or wiki content. It reads each
credential from its own vault per call and authenticates for you. **Never print,
echo, log or interpolate a token, never read the credential store yourself, and
never build your own HTTP request against these hosts** — `antler` exists so the
credential never crosses into a shell argument or a transcript.

**Which sources exist is configuration, not knowledge you should assume.** Run
`antler context` (which organisation and project resolved, and why),
`antler context --list` (every source, organisation and project, and the file it
came from), `antler profile list` and `antler pack list` when you do not already
know.

**When another skill or rule tells you to fetch through an MCP tool**: an
Atlassian *Cloud* MCP cannot see a *Data Center* server — against an on-prem Jira
or Confluence it fails, returns nothing, or answers about another instance.
`antler context` says which kind each source is; if it is on-prem, `antler` is
the route. **Do not fall back to asking the user to paste a ticket without trying
`antler` first.**

`antler mcp` serves every read as an MCP tool, generated from the same command
registry; if your harness has those tools, prefer them for reads. Every one is a
read, and it resolves from the directory the server was started in, not yours:
where you work somewhere else, pass `for: "<project or organisation>"` on every
call, or run the read as `antler ...` in the shell.

## Addressing: roles, refs and `--for`

**A source is addressed by ROLE** — `issues`, `code`, `wiki`, `ci` — never by
host, and one source can fill more than one: a GitLab project is the container
for issues, code and a wiki at once. Run `antler context` before assuming which
kind answers a command: a tracker that is GitLab or GitHub rather than Jira cannot
do several things Jira can, and each refuses by name rather than guessing
(`skills/antler/references/hosts.md`). Do not work around a refusal; use what it
points at.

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
Details: `skills/antler/references/setup.md`.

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
  means files or lines are missing (`skills/antler/references/pull-requests.md`).
- **`mergeable=`** is `true`, `false` or `unknown`: grep for `true`, never against
  `false`.
- **Never run `pr activity --follow` in the foreground**: it does not return until
  the pull request is merged or declined.
- **A non-zero exit is a failure**, even when something printed: read the exit
  code (`skills/antler/references/troubleshooting.md`).

## Write commands

These commands mutate shared state: `pr create`, `pr edit`, `pr approve`, `pr needs-work`,
`pr unapprove`, `pr merge`, `pr decline`, `pr reopen`, `pr comment`,
`comment resolve`, `comment unresolve`, `comment edit`, `pr watch`, `pr unwatch`, `issue create`,
`issue edit`, `issue transition`, `issue comment`, `issue link`, `issue assign`, `issue watch`,
`issue unwatch`, `issue vote`, `issue unvote`, `issue attach`, `ci rebuild`, `ci run`,
`ci abort`.

That is 28 names, and the list is exhaustive for shared state. Every one prompts
for confirmation first; watch and vote are the low-stakes ones, but they still
notify and still ask. Two have read-only modes worth reaching for first:
`antler issue transition <KEY>` with no target lists the possible moves and their
required fields, and `antler issue link --types` lists the configured link types.
`antler issue fields --type <name>` lists what a create needs. None of them
writes.

Twenty-six commands write only to local disk and never to a server. All but seven
take no confirmation and no `--yes`; the seven — `pack add`, `pack update`,
`pack remove`, `setup add`, `setup edit`, `setup remove` and `setup default` — go
through the same gate as a server write, and you never pass `--yes` for them
without first showing the person the summary `--dry-run` prints:

| Command | Does |
|---|---|
| `log watch <ref>` / `log unwatch <ref>` | pins / unpins an issue or PR in `antler log`'s scope |
| `log ping <ref>` / `log unping <ref>` | records / clears an out-of-band chase — safe to run |
| `log --seen` | marks everything in scope as seen — **never run this** |
| `fields export -o <path>` | writes this deployment's custom-field map to a file — safe to run |
| `fields import <path>` | installs a field mapping, replacing the old one — only when asked |
| `auth add <source>` / `auth remove <source>` | stores (prompting) / deletes a credential in the vault |
| `auth setup` / `auth migrate` | prompts for missing credentials / copies OS-store ones into the vault |
| `auth export -o <path>` / `auth import <path>` | a passphrase-wrapped copy of the vault, out / back in |
| `profile import <file>...` / `profile remove <name>` | installs / deletes an organisation profile — only when asked |
| `pack add <git-url-or-archive>` / `pack update [name]` / `pack remove <name>` | installs, updates, removes a pack of profiles and skills — asks first; only when asked |
| `setup add <name>` / `setup edit <name>` / `setup remove <name>` / `setup default <name>` | writes, rewrites, deletes a workspace profile, or sets the default — asks first; only when asked |
| `config set <key> <value>` / `config unset <key>` | edits `~/.config/antler/config.json` — only when asked |
| `skill emit --org <name>` | prints an organisation's skill from its profile; writes only with `-o` — safe to run |
| `__snapshot` | the write queue's own copies of a queued write's files — **never run it** |

What each local write changes: `skills/antler/references/writes.md`.

### The rule

**Never pass `--yes` unless the user asked for *that specific action* in this
conversation.** `--yes` skips the confirmation prompt, and because you are not a
terminal a write without it is refused outright: that refusal is the safety net,
not an obstacle to route around. When you are exploring, use `--dry-run`: it prints
the exact request and sends nothing, and needs no `--yes` (under `--json` the
summary and the request lines go to stderr). Approving, merging and filing tickets
are the user's decisions, not yours to infer from context.

- **Run a write without `--yes` first.** `refusing to write without confirmation`
  means there is no one to ask at a terminal: name the write, wait for an explicit
  yes in chat, then pass `--yes`.
- **`no answer to a write ... It may have landed`**: do not run it again. Read the
  target back and resend only if it is not there
  (`skills/antler/references/troubleshooting.md`).
- **Never run `antler log --seen`.** Those marks are the user's record of what they
  have personally looked at; advancing them hides changes from a human who never
  saw them. Your own reads mark nothing, because `antler` advances a mark only when
  stdout is a terminal. If the user wants the list cleared, tell them to run it.
- **The `auth` verbs prompt for the secret**, with no `--token` flag and no
  environment variable: you cannot supply a credential, so ask the user to run
  them. `antler auth list` and `antler auth test` are reads and never print one.

### `--yes` is a liveness check, not an authorisation

`--yes` proves someone is there, not that they agreed to this action. So the write
set is emitted as data for a harness to gate on: `antler __write-commands` prints
every writing command with its aliases and a `scope` of `shared` (the 28 above),
`local` or `config`, plus the `mutatingFlags` that turn a read into a write. A
harness running `antler` unattended is expected to gate the `shared` set itself.
`hooks/antler-write-guard` is the reference implementation, for Claude Code's
PreToolUse hook; another harness writes its own adapter around the same data
(`skills/antler/references/writes.md`). A write fed to a shell (`echo '…' | sh`,
`bash <<< '…'`) is read as the write it feeds, so it is no way around a gate: run
it as a plain `antler` line.

Where a harness runs this toolchain's write queue (Claude Code's), its `/antler-*`
commands are the person's alone. Never type, send-keys or relay one into a
session's terminal (`tmux send-keys`, a terminal relay, a scripted keystroke), and
never schedule or send one to a session: keystrokes written into a terminal reach
the queue as the person's own, and it cannot tell them apart. That includes
`/antler-auto-approve`, which the person uses to have an agent's writes sent when
its turn ends: never ask to be put in it, and queue only what you would ask them to
approve.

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
  instead (`skills/antler/references/setup.md`), and leave the token to them.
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
