# The write queue

In an interactive Claude Code session with the antler plugin, an agent's
antler writes do not run when the agent asks: each waits in one queue until
you approve or deny it. Nothing waits for an answer -- the agent goes on
working, and is told how each write ended once you decide, without a turn of
its own unless it has something to do. It works in the terminal and in the
desktop app.

The queue is part of the plugin (a Claude Code mod, `mod/`); see the README
for installing it. How it is built -- the one place it sends, where a queued
write is stored, how write numbers are kept unique -- is in
[docs/architecture/write-queue.md](architecture/write-queue.md).

## What you see

- **The agent's answer.** A write the agent runs (`antler pr comment …`, or
  one of the write tools) is not run: it is answered `QUEUED — NOT SENT
  (antler write #<n>)`, or `QUEUED as #<n> (chain of <k>)` for several writes
  that must not happen apart. Each comes with an abridged dry run of what it
  would send: the summary and the request lines, without the request body,
  cut at 12 lines. You see the whole dry run in the list (Show details).
- **The strip.** While any write waits, a row above the prompt names them
  (`antler · 3 waiting  #1 pr approve 840 · #4 chain of 2 …`), in its warning
  colour once the agent's turn has ended with some left. `/antler-strip on`
  or `off` shows or hides it for the session.
- **A card under each write tool call**, drawn in the transcript: what the
  call files, one labelled row per argument, and how it ended:

  ```
  ⏳ WAITING · #1 · Pr comment 823
  Id       823
  File     src/a.ts
  Message  first line
           second line
  ```

  `⏳` waiting or approved, `↗` sending, `✅` sent, `❌` failed or denied, `⊘
  REMOVED` taken back or dropped. A long value shows three lines and `(+N
  lines)`; ctrl+o, the expanded transcript, shows it whole. A chain has one
  numbered section per step. Writes made as Bash lines keep their plain Bash
  rows. The card only draws: it has no buttons.
- **The result.** Once you decide, the agent gets one message starting
  `[antler-queue]` with every decided write's outcome, one line each, and you
  see it drawn as a short card:

  ```
  antler · 3 decisions
  ✅ #1 Pr comment 823 → posted comment #55
  ❌ #2 Pr merge 7 failed: HTTP 409
  ❌ #3 Pr approve 7 denied: not today
  ```

  A line names the write by its short command, never its body, and for a
  sent write carries only antler's result line (`posted comment #55`, or
  `sent` when antler printed none), never the confirmation summary it prints
  first. The message tells the agent that sent writes are done and need not
  be read back.

## When the agent is told

How the message reaches the agent depends on how the round ended:

| The round | The agent |
|---|---|
| Anything failed (a send that timed out included), was denied, or a chain step failed, was struck or did not run | told at once, as a message; it has something to do |
| Everything was sent, and the agent said what it will do next (`then`, below) | told as a message, which wakes it to go on |
| Everything was sent and nothing waits on it | not woken: you see the card, and the outcome rides along with the agent's next request |

A message enters the turn the agent is in the middle of, after the tool calls
under way, when there is one; otherwise it starts a turn. The quiet outcome
starts none: if the agent is idle, you see the card and it reads the outcome
when you next type to it.

**The hold.** When you approve the writes one at a time, a quiet outcome waits
while the agent still has writes of its own waiting for you, so a run of
decisions reads as one message instead of one each. It never waits longer than
two minutes, and a round that needs the agent (a failure, a denial, or a write
with `then`) is never held. After a reload the wait may start afresh.

**`then`.** An agent that needs a result to go on (a new ticket's key, a PR's
id) sets `then` on the write: one line saying what it will do once the write
is sent. That outcome wakes it. A subagent's `then` is ignored, and a write
made as a Bash line cannot carry one, so its sent outcome is always quiet.

If this Claude Code cannot append to the session, every outcome is sent as a
message that wakes the agent, as before. That Claude Code's handling of the
quiet outcome and of a message entering a running turn is read from its
declarations (2.1.337), not measured in a live session.

## Deciding

**By typing**, at the prompt, even while the agent is mid-turn:

| Command | Does |
|---|---|
| `/antler-approve <ids>` | approve these (`1 2 6`, or `#1`) |
| `/antler-approve-all` | approve every waiting write |
| `/antler-deny <id> <reason>` | deny one, with your reason, which the agent is told word for word |
| `/antler-deny-all <reason>` | deny every waiting write |
| `/antler-strike <id>.<n> <reason>`, `/antler-dismiss <id>` | for a PR review chain only -- see [docs/orchestrator.md](orchestrator.md#what-it-asks-of-you) |

An id that is unknown, no longer waiting, or a chain's step (`4.1`) changes
nothing and is reported; the others in the command still apply. Approved
writes run one after another in id order, and one failing does not stop the
rest.

**From the list**, `/antler-queue`: arrows move, Enter picks, Esc closes. One
row per write not yet reported, and a last row, Approve all waiting. Picking a
waiting write opens Approve, Deny and Show details; Deny asks for a reason,
offering a few beside your own words (empty, or `No reason`, denies with
none). Show details draws the whole preview, a chain step by step.

**What approving does.** The dry run is made again first, however recently
the write was queued -- for a chain, again just before each step runs. A
write whose preview changed since is not sent: it goes back to waiting with
the new one for you to look at again, and the agent that queued it is told
so, with what it reads now, so it can say what changed; a chain's step whose preview
changed fails and stops the chain there. Otherwise the write runs as queued,
from the directory it was queued in (a shared write queued in a linked
worktree may be stored with the repository's main working tree instead, when
the dry run there is identical, since a worktree is often gone before you
decide). When the dry run cannot be made again -- the directory no longer
exists, say -- nothing is sent and the outcome says why. A
file the write reads (`issue attach`, `fields import`, `profile import`,
`pack add <archive>`) was copied when it was queued, and that copy -- the one
whose contents you were shown -- is what is sent; a copy changed since is not
sent.

## What is queued, and what is not

Every antler invocation that is not a read is queued, in every directory and
from a subagent as well as the main conversation: shared writes, local and
configuration writes, the `--init` forms, and the `-o` forms of `fields
export` and `skill emit`. Not queued:

- **`antler auth …`** goes to Claude Code's own prompt: a credential never
  passes through the queue.
- **`antler log --seen`** is answered `NOT RUN`: seen marks advance only in
  your own terminal, so run it yourself (`! antler log --seen`).
- **`--dry-run`, `--help`, and an argv antler cannot parse** run as they
  would without the queue. So does everything in a non-interactive (`-p`)
  session, and in other harnesses.
- **A compound line** -- a pipe, `cd … && antler …`, `$(…)` -- holding a write
  is refused, naming each write in it, in order, and how to run each as a
  plain line, so nothing in it runs half-way. A quoted heredoc or one `< file` on a plain
  line is fine, and captured when queued.

## What the agent can do

- **Queue writes that belong together** with the tool
  `mcp__antler__request_writes`: one chain, decided whole, run in order, the
  first failure stopping the rest. A write that needs an earlier write's
  output (the key of a created ticket) cannot be in the same chain.
- **Take one back** with `mcp__antler__queue_remove`, while it still waits
  and only if it queued it itself. Nothing is sent and nobody is asked; a
  toast says which numbers went.
- **Use one tool per write command**, `mcp__antler__<group>_<verb>`
  (`pr_comment`, `issue_transition`), whose arguments are the command's: a
  call is queued exactly as the Bash line would be.

## Letting it approve by itself

`/antler-auto-approve on`, `off` or `bypass`; bare, it says which is set. It
lasts for the session, and `/clear` ends it.

- **`off`**, the default: every write waits for you.
- **`on`**: five seconds after the agent's turn ends, auto mode's own
  classifier has judged each waiting write against what you asked for in the
  conversation. What it allows is sent as if you had typed
  `/antler-approve-all`; the rest waits for you, with the reason in the strip
  and a toast. It needs Claude Code to be in **auto mode**: in any other mode
  nothing can judge a write, so all of them wait and a toast says so.
- **`bypass`**: everything waiting is sent when the turn ends, with no
  countdown and nothing asked: no classifier, no permission rule, and a PR
  review chain too. The strip says `BYPASS` in its warning colour the whole
  time, a hidden strip included.

Either way it is still the queue: writes go in order, each dry run is made
again just before its send, a chain stops at its first failure, and a review
chain whose pull request has moved is not sent. Every automatic round is
announced: a toast names the numbers, the card is headed `2 auto-approved` or
`2 bypassed`, and the agent is woken with the outcome and told that the writes
were approved automatically.

What `on` always leaves to you: a write the classifier denies or gives no
verdict on within a minute, one whose dry run failed or came out different
from what was judged, one too long to be judged whole (20,000 characters, or a dry run of 24,000), a
PR review chain, and any write your own permission rules name under `ask` or
`deny`. You need no rules; one is for a write `on` should never send without you.
`bypass` reads no rules, a `deny` included:

```json
{ "permissions": { "ask": ["Bash(antler pr merge *)", "mcp__antler__issue_transition"] } }
```

A rule is tried on the line as written and with the command put first, so
`Bash(antler pr merge *)` also holds `antler --for acme pr merge 7`.

To stop it under `on`: start typing (it waits while the prompt box holds a draft,
and a prompt you send cancels it until that turn ends), or `/antler-auto-approve off`. A turn you interrupt with
Esc, or one that ends in an error, sends nothing; nor does anything while the
`/antler-queue` list has the keyboard, under `on`. A background agent's write
queued while the main agent is idle starts the countdown itself.

Under `bypass` a dry run that came out different is sent as it now reads, and
the outcome says so; one that fails is not sent.

Two plugin settings (`/plugin`, antler): `autoApprove` (`off` or `on`) is what a
new session starts with, and `autoApproveSeconds` (0 to 600) is the countdown.
`bypass` has no setting: it is typed each session.

## Who decides

Only you, by a press or by the standing approval above. A decision -- every `/antler-approve`, `-approve-all`, `-deny`,
`-deny-all`, `-strike` and `-dismiss`, and `/antler-queue`, `/antler-strip`,
`/antler-auto-approve` and every `/antler-orchestrator` verb but `status` -- counts only when Claude
Code stamps it as your own entry: typed at the prompt, sent through the
Remote Control bridge, or the desktop app's own turn (that a command typed
in the desktop app arrives that way is read from Claude Code's API, not
measured). One that came from
anywhere else -- a scheduled prompt, another session's message, a plugin --
is answered `Not run: … This one came from <where>, so nothing was changed`,
with a toast so you see it.

**What this cannot tell apart: anything that types into your terminal.**
Keystrokes another process writes into the session's terminal (`tmux
send-keys`, a terminal relay, an `osascript` keystroke) arrive as yours. The
write guard asks you before any Bash line that names one of these commands
runs, and the agent skills tell an agent never to type, send-keys or relay an
`/antler-*` command; a program that writes to your terminal some other way
still decides as you.

## When the session ends

`/exit`, `/clear` and `/resume` ask first when writes are waiting (whether
Claude Code's built-in commands always reach the mod is not verified). Writes
still waiting when the session ends are dropped -- their cards read `⊘
REMOVED` and `not sent` -- while a send already running finishes and is
reported. Write numbers carry on across a `--resume`, so a number read off
the old transcript does not name a newer write.

## If writes are never queued

The queue runs the same `antler` the write guard asks:
`$ANTLER_WRITE_GUARD_BIN` if set, then the one on your `PATH`, then the
plugin's own `bin/antler`, the first that answers. The desktop app starts it
from its own `PATH`, which may not include `~/.local/bin` -- the first thing
to check when writes are never queued there.

At the start of a session the plugin asks that `antler` for its version. When
none answers, or its version is not the plugin's, it says so once per plugin
version in the transcript, with what it found and how to install the matching
one -- or, when the `antler` found is newer than the plugin, the plugin update
that brings it level (`claude plugin marketplace update antler && claude
plugin update antler`). It never downloads anything itself.
