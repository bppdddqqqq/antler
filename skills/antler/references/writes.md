Read this when you are about to make your first write in a session, and whenever a write is refused, queued or answered in a way you did not expect.

# Writing through antler

SKILL.md's "Write commands" is the list of what writes and the short form of
every rule; this file is each rule in full. The person-facing page for the queue
is `docs/write-queue.md` in antler's repository.

## The rule, wherever you run

Never pass `--yes` unless the user asked for *that specific action* in this
conversation. `--yes` skips the confirmation prompt, and because you are not a
terminal, a write without it is refused outright — that refusal is the safety
net, not an obstacle to route around. When you are merely exploring, use
`--dry-run`: it prints the exact request and sends nothing, and it does not need
`--yes`. Under `--json` the confirmation summary and the `--dry-run` request lines
go to stderr, so read both streams when you dry-run with `--json`.

Running without `--yes` first is safe either way: with no queue, antler refuses
and sends nothing. Pass descriptions and comment bodies on stdin (`-d -` with a
quoted heredoc or `< file`), not `$(cat file)`: the queue accepts those forms and
shows the body. `--dry-run` and `--help` are never queued.

## `--yes` is a liveness check, not an authorisation

`--yes` proves someone is there, not that they agreed to this action. So the
write set is emitted by the binary as data, for a harness to gate on:

    antler __write-commands          # JSON: every writing command, its aliases, its scope

Each entry carries the grouped `path`, every `aliases` spelling that still
resolves, and a `scope` of `shared` (mutates the tracker, the code host or the CI
server — the 28 in SKILL.md), `local` (this machine's disk only) or `config`
(`fields import`, the `auth` verbs, `profile import`/`profile remove`, the `pack`
verbs, `config set`/`config unset` and `setup add`/`setup edit`/`setup remove`/
`setup default`: local, but each changes how every later command resolves or
authenticates here). `log --seen` is a flag rather than a command, so it is not in
the list; its write is local. The document also carries `mutatingFlags`, the flags
that turn a read into a write.

`hooks/antler-write-guard` is the reference gate for Claude Code's PreToolUse
hook: the plugin arms it, and `./install.sh` only links it, for the person to wire
into their settings. Another harness writes its own adapter around the same data.
It is a POSIX `sh` front for `antler __guard`, the guard compiled into the binary.

- It stays silent for `--help` and `--dry-run`, which send nothing, and for a
  shared write without `--yes`, which `antler` itself refuses when there is no
  terminal. It asks for everything else in the gated scopes.
- It approves, without any prompt, a command line it can prove writes nothing —
  `antler` reads and queries, `--help` and `--dry-run`, piped through
  `jq`/`head`/`tail`/`grep`/`wc` at most, no `>` redirection. So prefer a plain
  `antler` line; anything else on the line goes back to asking.
- **A line that feeds text to a shell is read as that text.** `echo 'antler pr
  merge 1' | sh`, `bash <<< '…'`, `source <(…)` and their kin are read as the
  command they feed, and a write fed that way is asked about like any other; text
  the guard cannot reproduce (a `$`-expansion, a backtick, a glob) is asked about
  whenever what produces it names `antler`. It is not a way around the queue or the
  prompt: run the write as a plain line instead.
- A call blocked with "antler's write guard could not run" means no `antler` on
  this machine answers `antler __guard` (none found, or a build older than the
  guard), so every call naming `antler` is refused, reads included: tell the user,
  and do not respell the line to get past it.

None of that changes the rule above: you still never pass `--yes` for a write the
user did not ask for.

## Where the antler-queue mod is on

In an interactive Claude Code session with the mod enabled, the user's approval of
any antler write that is not a read is a decision in its queue (a typed command or
its list), not a line in chat. That covers shared, config and local writes alike,
writes made by a flag (`context --init`, `config --init`) and the `-o` forms of
`fields export` and `skill emit`, from any directory, and from a subagent too. The
exceptions:

- `antler auth` verbs are never queued; they go to the write guard's prompt,
  because a credential never passes through the mod.
- `antler log --seen` is not run and not queued: the answer starts `NOT RUN`,
  because seen marks only advance on a terminal. Do not run it; tell the user
  to run it themselves (`! antler log --seen` in their prompt).
- An input file that is a directory (`issue attach K somedir/`) goes to the
  guard's prompt. `antler pack add <local directory>` is not one: it queues
  with its dry run, and the directory is read when the write is sent, not
  copied (only a `.zip`/`.tar.gz` archive is copied).
- A `-p` (non-interactive) session, and any other harness, has no queue.

So:

1. Run the write **without `--yes`**, and without asking in chat first. A
   command that takes no `--yes` is sent without one; a command that takes no
   `--dry-run` shows its one-line description and `No preview: ...` in place
   of a dry run.
2. If the answer's first line is `QUEUED — NOT SENT (antler write #<n>)` (a
   chain's is `QUEUED as #<n> (chain of <k>)`), the queue is the user's
   approval: do not also ask in chat, do not retry, and do not check for the
   write. The user decides with
   `/antler-approve <ids>`, `/antler-approve-all`, `/antler-deny <id> <reason>`,
   `/antler-deny-all <reason>` or the `/antler-queue` list; a round of decisions
   is reported once nothing is still being sent: one where anything failed or
   was denied, or that carries `then`, as one `[antler-queue]` message, and one
   where every write was sent and none carries `then` with your next request. A
   denial's reason is the user's own words: read it, act on it, and queue a
   corrected write as a new one.
   **How you are told.** A failure, a timed-out send, a denial or a chain step
   that did not run always arrives as an `[antler-queue]` message, promptly:
   act on it. So does a write the user approved that went back to wait
   because its dry run, made again before the send, changed: tell the user what
   changed if you can see it, and do not queue it again (take it back with
   `queue_remove` if it is no longer the write you meant). When every write was sent, the outcome is one line per write, with
   `→` antler's result line (`posted comment #55`, `created PROJ-7`; `sent` when
   it printed none), and it is not a reason for a turn: it reaches you with your
   next request, without waking you. Sent writes are done, and that line is
   antler's result: do not read them back to check; read one back only when your
   next step needs something the line does not show (after `pr edit`, its
   reviewers: references/pull-requests.md).
   If your next step needs the result (a new ticket's key, a PR's id), set the
   optional `then` on the write tool or on `request_writes`, one line saying what
   you will do once it is sent (200 characters at most): a sent outcome then
   arrives as a message that wakes you, quoting it. A Bash-line write cannot
   carry `then`, so its sent outcome always arrives with your next request:
   use the tool when you need to be woken. A subagent's `then` is ignored, and
   a subagent never sees the message, so it
   names `antler write #<n>` in its report and does not wait; the outcome goes to
   the main conversation and names the agent.
   **A queued write is tied to the directory it was queued from.** Just before
   sending, the queue runs its dry run again in that directory. If the directory
   is gone (most often a git worktree removed after the push), the write fails
   `NOT SENT — antler could not preview it again`, and nothing is sent. So push
   with `git -C <worktree> push` rather than `cd`-ing into the worktree, queue
   from a directory that outlives the decision (the main checkout), and remove
   a worktree only once every write queued from it has its outcome. If it
   happens anyway, confirm on the server that nothing was sent, then queue the
   same write again from an existing directory.
3. If antler refuses with `refusing to write without confirmation`, there is no
   queue (the mod is off, or a `-p` run). Fall back to the rule above: name the
   write, wait for an explicit yes in chat, then pass `--yes`.
4. For writes that must not happen apart, all known now (reply then resolve a
   known thread, comment then transition a known issue), call
   `mcp__antler__request_writes` with `commands` and an optional `why`. Each
   entry is a plain `antler …` line (one stdin form each) or, preferably, a
   write tool's call as `{"tool": "<name without mcp__antler__>", "args":
   {…}}`, e.g. `{"tool": "comment_resolve", "args": {"id": "823",
   "comment_id": "12"}}`: `args` are that tool's own schema (load it with
   ToolSearch, never `--help`), and a body is plain text in its argument,
   reaching antler on stdin, so write no heredoc or quoting. The two forms
   may be mixed. It queues them as one chain, answered `QUEUED as #<n> (chain
   of <k>)` at once with each step's dry run under it, its body left out (so do
   not dry-run a step first unless you need the request body it would send),
   and never waits: the user approves or denies the chain whole, the commands
   run in order, and the first failure stops the rest (reported
   `not run`). One command in the list queues a plain item. It takes any write
   the queue would (every scope but `auth`, not `log --seen`). It refuses unless
   the queue is active — then step 3 applies.
   **A write that needs an earlier write's output** (the key of a created issue,
   the id of a new PR) cannot be in the chain: queue the first write with `then` set
   (saying you will queue the next), end your turn, and queue the next as a new
   write when the outcome message arrives with the output.
5. **A write queued by mistake** (a wrong id, a typo in a body, a write no
   longer wanted) is taken back with `mcp__antler__queue_remove` and the
   `ids` from its `QUEUED` answers, before the user decides it: nothing is
   sent, the user is not asked about it, and no outcome message follows. A
   chain goes whole, by its one number. Only a write still waiting, and only
   one you queued yourself (a subagent its own), can be removed; to correct
   one, remove it and queue the fixed write. Never re-queue a corrected write
   while the wrong one still waits.
6. A write line must be a plain `antler …` line. A compound line (a pipe,
   `cd … && antler …`, `$(…)`, a wrapper) holding a write other than `auth` is
   refused with `NOT RUN`. It names the plain line to run only when that exact
   line, alone, is the same write in the same place; otherwise it says how to
   write one: start it with the word `antler` (not a path), literal arguments
   (no `$(…)`, `$VAR` or redirection), and any `cd` as a command of its own
   first. That line queues. A compound dry run or `--help` is let through.
7. A file the write reads (`issue attach`, `fields import`, `profile import`,
   `pack add <archive>`) is copied when the write is queued, and the copy is
   what is sent, so what the person approved is what is uploaded; the copies
   are removed after the outcome. A file that cannot be read is refused with
   `NOT RUN` and nothing is queued. `profile import` and `fields import` show
   the file itself in the row; one that is not UTF-8 text of at most 64 KiB is
   refused with `NOT RUN`.

The person can let writes go by themselves with `/antler-auto-approve`: `on`
(auto mode's classifier judges each) or `bypass` (all of them). Then what you
queued is sent when your turn ends, and you are woken with an `[antler-queue]`
message saying it was approved automatically. Nothing else changes for you:
queue as always, end your turn to let the writes go, and take back a mistake
with `queue_remove` before you do. A write it leaves waiting is the person's to
decide: do not queue it again or reword it to get it through. Never run the
command or ask to be put in it, and never call `judge_write`, the queue's own.

The queue's commands, strip (`/antler-strip on|off`), `request_writes` and
`queue_remove` appear at session start in a directory antler is configured for,
and elsewhere from the first queued write.

## Write tools, where the queue is on

Each write command is also a tool, `mcp__antler__<group>_<verb>` — `pr_comment`,
`pr_create`, `issue_comment`, `issue_create`, `issue_transition` and
`issue_assign` are loaded from the start, and any other is found with ToolSearch
(`select:mcp__antler__pr_merge`, or "antler pr merge"); its schema holds the
arguments, so no `--help` is needed. Prefer it to a Bash line: `pr_comment`,
`pr_approve`, `pr_create`, `issue_comment`, `issue_transition`, `issue_create`,
`comment_resolve` and the rest take the command's arguments by name (`id` for a
PR, `key` for an issue, `file` as an array for `issue_attach`, `for` for the
organisation, as `--for`; `project` is the command's own project key, e.g.
`issue_create`'s Jira project). A body (`message`, `description`) is plain text in
its parameter; it reaches antler on stdin, so write no heredoc. The call is queued
exactly like the Bash line (`QUEUED — NOT SENT (antler write #<n>)`, same steps 2
and 3 above), and the queue is the approval. There is no `wait`: a call that still
passes `wait: true` is queued without waiting, and the result arrives as the
outcome message describes in step 2 (`then` is the tool's way to ask for
it). A call the queue cannot take is refused with "nothing was queued". Stay in Bash for `auth`, for flag-made writes (`context --init`,
`config --init`), for `log --seen` (not run at all), and when the tools are absent
(no queue). The tools send nothing from the call itself; the person's decision
does.

## Who decides: the person's commands are theirs to type

A PR review chain in the queue (one with an origin, queued by the orchestrator's
routine) belongs to the person: `mcp__antler__queue_remove` cannot remove it, and
an agent never runs `/antler-orchestrator`. Nor does it schedule, send or submit
any `/antler-*` command (a `CronCreate` or `/loop` prompt, a `SendMessage`): the
queue decides only on a command the engine stamps as the user's own entry (typed
at their terminal, or sent through Remote Control or the SDK host), refuses any
other with `Not run`, and tells the user it did. Never type, send-keys or relay
one into a session's terminal either (`tmux send-keys`, an Orca or other terminal
relay, a scripted keystroke): keystrokes written into a terminal reach the queue as
the user's own, and it cannot tell them apart, so the write guard asks about any
Bash line that names one.

## The antler the plugin runs

The queue, the write guard and the MCP server all run the same `antler`:
`$ANTLER_WRITE_GUARD_BIN` if set, then the one on `PATH`, then the plugin's own
`bin/antler`. When none answers, or its version is not the plugin's, the plugin
tells the person once per plugin version at session start, in a transcript line
that never reaches you, naming what it found and how to install the matching one;
it downloads nothing itself. What you see is the symptom instead: no antler tools,
writes never queued, the guard blocking every call that names `antler`, or a
command or flag the binary does not know. Name the symptom to the user and point
them at that notice (or `doctor.sh`); do not work around it.

## The local writes, in detail

The local-write table in SKILL.md names them; what each is for:

- `log watch`, `log unwatch`, `log ping`, `log unping` and `log --seen` write
  `~/.local/state/antler/seen.json` (timestamps only). Only `--seen` is
  forbidden to you; see SKILL.md.
- `fields export -o <path>` writes this deployment's custom-field name-to-id map
  to a file, and is safe to run any time (bare `fields export` only prints).
  `fields import <path>` is a different kind of local write: it installs the
  fragment under `~/.config/antler/profiles/`, and that permanently changes how
  every later `--field <name>` resolves for that organisation on this machine —
  an override with a server fallback, but one that **replaces** the whole mapping
  rather than adding to it. Run it only when the user actually asked for that
  mapping to be installed, not while merely exploring.
- `skill emit --org <name>` prints an organisation's SKILL.md, generated from its
  profile, and writes nothing at all unless `-o <path>` is given.
- The `auth` verbs write the credential vault under `~/.config/antler/`, never a
  server; references/setup.md says what each does and which you may run.
- `profile import <file>` validates a profile and installs it under the name it
  declares, and `profile remove <name>` deletes one; both change which
  organisations, sources and projects every later command resolves against.
  `profile list` and `profile show <name>` are reads.
- `config set <key> <value>` and `config unset <key>` edit
  `~/.config/antler/config.json` by key, each refused, with nothing written, when
  the result is a file antler would not load. `config get <key>` is a read.
- `pack add`, `pack update` and `pack remove`, and `setup add`, `setup edit`,
  `setup remove` and `setup default`, go through the same gate as a server write:
  they print what they will change and ask on a terminal, and without one refuse
  unless `--yes` — which you never pass for them on the person's behalf without
  showing them that summary first (`--dry-run` prints it and changes nothing).
  `pack add` and `pack update` also decide which hosts the person's tokens are
  sent to, printing every host and plugin the pack declares and, for an update,
  what changed; `pack remove` removes the organisations the pack declares.
  `pack list` is a read; the setup verbs are in references/setup.md.
- `__snapshot` is hidden and never yours to run: it makes and checks the copies
  of the files a queued write sends, under `~/.local/state/antler/queue/`, and
  the write queue runs it itself.
