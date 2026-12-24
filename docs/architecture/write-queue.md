# The write queue: how it is built

`docs/write-queue.md` is the person's page: what they see, how they decide,
what is and is not queued. This page is the mechanism behind it -- the one
place the mod sends, the queue's states and storage, how a decision is known
to be the person's, and what the cards and the result message are made of --
for whoever changes `mod/queue/`.

## What it runs

A `$.process.run` from a hooks module is not a Bash tool call, so the write
guard never sees what the mod runs. Besides antler's hidden helpers
(`__classify`, `__snapshot`, `__write-tools`, `__write-argv`), `context`, the
write guard's `--list-writes` and two git reads (`git rev-parse`, `git worktree
list --porcelain`, to find a worktree's main working tree), the mod runs a queued write only after
`antler __classify` gave a write scope, through a single send function that
needs a press; `tests/test_mod_send_site.py` pins that `--yes` appears only in
that function, that only the decide core (`mod/queue/decide.ts`, which every typed
command, menu and dialog decision goes through) mints the
decision it needs, and `request_writes` never does, and that the runner it uses is imported nowhere else and
called only there and by the dry-run preview (the mod's own test kit cannot
read source files). A preview is
run only when `__classify` reads the argv with `--dry-run` appended as a clean
dry run.

## The queue

In an interactive Claude Code session, an agent's plain `antler …` write is not
run: the mod answers `QUEUED — NOT SENT (antler write #<n>)` and holds it for
the person. Every invocation `antler __classify` does not read as a read is
queued, in every directory: shared, `config` and `local` writes, writes made by
a flag (`context --init`, `config --init`) and the `-o` forms of
`fields export` and `skill emit`, and from a subagent as well as the main loop.
A subagent is told to name `#<n>` in its report; the outcome goes to the main
conversation and names the agent. Where `--yes` is not a flag of the command it
is not sent, and where `--dry-run` is not, the list's details show the command's
one-line description and "No preview: …" in place of a dry run.

Not queued:

- `auth` verbs go to the write guard's prompt; a credential never passes the mod.
- `antler log --seen` is answered `NOT RUN — run it yourself`: the seen marks
  advance only on a terminal, so a send from the mod would mark nothing.
- An input file that is a directory (`issue attach K somedir/`), which the
  snapshot refuses, goes to the guard. `pack add <local directory>` has no
  input file (only a `.zip`/`.tar.gz` archive is one), so it queues with its
  dry run and the directory is read when the write is sent, not copied.
- `--dry-run`, `--help`, an argv antler cannot parse, and non-interactive
  (`-p`) sessions go on as before, as do other harnesses.
- A compound line (a pipe, `cd … && antler …`, `$(…)`, a wrapper) holding a
  write the queue takes is refused; one whose only writes are `auth`,
  `log --seen` or a hidden command goes to the guard, as those do run plain.
  The refusal names every write in the line, in order, so `approve && merge`
  loses neither; it names the plain line to run for each only
  when that line appears in the compound line as a command of its own, spelled
  `antler …` with literal words, reads back as the same argv, and nothing else
  in the line changes where or how it runs (a `cd`, a `VAR=` or `export`, a
  pipe); otherwise it says how to write one and to run any `cd` first. The mod
  finds the writes with the guard's `--list-writes` mode. A compound dry run or `--help` passes. A quoted heredoc
  and a single `< file` on a plain line are accepted, and captured when queued.

Files a queued write reads (`issue attach`, `fields import`,
`profile import`, `pack add <archive>`) are copied when it is queued by the
hidden `antler __snapshot` into antler's state directory, and the copy is what
is shown and sent, so the upload is what the person saw. Each copy's sha256 is
recorded with the item, and the send has antler check it first: a copy changed
after it was queued fails as `NOT SENT` instead of being sent. `profile import` and
`fields import` have no dry run, so their row shows the copied file itself
(folded like any preview); a file that is not UTF-8 text of at most 64 KiB is
refused with `NOT RUN` rather than queued unseen. The copies are removed after
the outcome.

The queue's UI (strip, commands, `/antler-queue`, `request_writes`, `queue_remove`) is there
from session start where antler is configured for the directory (a marker,
`.antler/project.json`, or roots), and elsewhere from the first queued write.
The mod registers `request_writes` and `queue_remove` again at the end of a
turn if the engine dropped them (seen after a permission-mode change).

There is one queue and nothing blocks. Every write is an item in it, answered
`QUEUED — NOT SENT (antler write #<n>)` (a chain: `QUEUED as #<n> (chain of
<k>)`); an item is `waiting`, then `approved`, `inflight`, `sent` or `failed`,
or `waiting` then `denied`. The persisted shape is `queue-4`; an older one is
migrated once.

- **The strip.** While any item waits, a row above the prompt names
  them (`antler · 3 waiting  #1 pr approve 840 · #4 chain of 2 …`), in its
  warning colour when the agent's turn has ended with some left.
  `/antler-strip on|off` shows or hides it (bare toggles; kept for the session).
- **Typed decisions.** Registered `immediate`, so they work while the agent is
  mid-turn: `/antler-approve <ids>` (`1 2 6` or `#1`), `/antler-approve-all`,
  `/antler-deny <id> <reason>`, `/antler-deny-all <reason>`, and for a routine chain `/antler-strike <id>.<n> <reason>` and `/antler-dismiss <id>`. An id that is
  unknown, not waiting, or a chain step (`4.1`) changes nothing and is reported
  per id; the others in the command still apply. Several approved items run one
  after another in id order, and one failing does not stop the others. Only a
  command the engine stamps as the person's own entry -- typed at their
  terminal, or through the Remote Control bridge or the SDK host -- decides:
  one that came from anywhere else is answered `Not run` and changes nothing
  (see [Who decides](#who-decides-the-origin-check), which also says what that stamp cannot
  tell apart).
- **The list.** `/antler-queue`, also `immediate`, opens a menu with the keyboard already on it:
  arrows move, Enter picks, Esc closes. One row per item not yet reported, and
  a last row, Approve all waiting. Picking a waiting item opens a dialog with
  Approve, Deny and Show details, each naming the item (`Approve #3`); text
  typed under Other denies with that text as the reason, and Deny alone asks
  once more for a reason, offering a few preset ones beside Other (empty or
  `No reason` denies with none). Show details draws the whole preview under the
  menu, a chain's step by step (`#4.1`, `#4.2`), scrolled with the pane, and
  leaves the keyboard on the menu; picking the item again opens the dialog. Approving makes the dry run again
  first, however recently it was queued; a plain item whose preview moved goes
  back to waiting with the new one, and a chain step whose preview moved fails
  (stopping the chain) and is reported. Otherwise it runs the stored command in its stored working
  directory with `--yes` and its captured stdin. When the dry run cannot be
  made again, nothing is sent and the write fails `NOT SENT`; when that is
  because the stored directory no longer exists, the outcome says so and
  names it, so the agent queues it again from a directory that exists.
- **The stored directory.** A write is stored with the directory it was
  queued from, with one exception: a `shared` write with a dry run, queued
  from inside a linked git worktree (not the main working tree), is stored
  with the repository's main working tree instead when the same dry run (same
  argv and stdin) made there gives exactly the same output and exit code. A
  worktree is often removed before the person decides, and the approval's
  re-check and the send both run in the stored directory. Git is only read
  for this (`git rev-parse --git-dir --git-common-dir`, `git worktree list
  --porcelain`, whose first entry is the main working tree; a bare one, or one
  that is not there, is skipped). Any difference, git error or timeout keeps
  the original directory, and `local` and `config` writes never move. It is
  safe because the stored preview is the one both runs gave and the approval's
  re-check, made in the main working tree, is compared with it: anything that
  resolves differently there shows as a moved preview, never a send. A chain
  moves only when every step would; otherwise it stays where it was queued.
- **The outcome.** One message starting `[antler-queue]` reports every decided
  item, sent once nothing is `approved` or `inflight` and the list does not
  have the keyboard (closing it, or focus leaving it, releases the message; an
  open but unfocused list holds nothing). While anything is ready the gate is
  also asked every 15 seconds, so an outcome is not stranded if the engine
  neither redraws nor closes the pane on Esc. Antler output in it is fenced as
  data; a deny reason is the person's words, verbatim, in a fence it cannot
  close. Items still waiting are not reported, with one exception: a single
  write the person approved whose re-preview moved, which goes back to
  waiting (Ruling 4), is told to the agent at once in an `[antler-queue]`
  message of its own (`rewaitedMessage`), with its new preview fenced, and
  submitted as a failure is. No outcome would ever name it, and an agent left
  with only the person's word that something "changed" could neither say what
  nor take the write back (measured: an abort whose confirmation held a
  running time went back on every approval). A routine's write is not told:
  the agent did not queue it.
- **`request_writes`.** The tool `mcp__antler__request_writes` takes
  `commands` and an optional `why`, queues them as one chain item and returns
  at once. The answer names each step with the preview it was queued with,
  labelled as a single write's answer labels its own (`Preview (dry run):`,
  `Preview unavailable:` or `What it does:`), so no step needs a dry run by
  hand first. The chain is decided whole, its steps run in order, the first
  failure stops it and the rest are reported `not run`; each step is checked,
  staged and previewed when queued and again just before it runs. A
  one-command list queues a plain item. It accepts what the Bash intercept
  would queue, through the same checks, copies and previews: every write but
  `auth` and `log --seen`. An entry is a plain `antler …` line or
  `{"tool": "<write tool>", "args": {…}}`, and a list may mix them: an object
  entry names a write tool without the `mcp__antler__` prefix (`pr_comment`;
  the prefixed name is taken too) and gives that tool's own arguments, which
  antler turns into the command and its stdin (`__write-argv`) exactly as for
  the tool's call. It then gets every check a line gets, and the tool call's
  own (it queues its tool's command and no other), so an agent never needs
  `--help` for a flag's spelling, and a body is plain text in its argument,
  with no heredoc or quoting. A refusal names each failed entry by its number,
  an object entry as `tool({…arguments…})`, cut at 200 characters. A write that needs an earlier write's output cannot
  be a step: the agent queues the first, ends its turn, and is woken by the
  outcome message. A reload mid-chain reports the earlier steps as sent, the
  cut-off one as "outcome unknown — it may have been sent; check the server",
  and the later ones as `not run`; nothing is sent twice.
- **`queue_remove`.** The tool `mcp__antler__queue_remove` takes `ids` and
  removes the writes the agent queued by mistake before the person decides
  them: nothing is sent, nobody is asked, no outcome message follows, and a
  toast tells the person which numbers went. A chain goes whole, by its one
  number. Only a `waiting` item goes, and only one the calling agent queued
  (a subagent's own by its agent id; the main loop's by having none): an
  approved, in-flight or decided item stays, each kept id answered with why.
  It needs no press, because it can only spare the person a question; the
  guard allows it by exact name, as `request_writes`.
- **Routine items.** The orchestrator's PR review routine
  ([docs/orchestrator.md](../orchestrator.md)) queues each review as one chain
  that carries an origin no agent can set (its strip entry reads `#7 review
  #1210 · 5`). Such a chain is decided differently from an agent's write:
  - **Strike.** The dialog of a waiting routine chain adds `Strike from #7`,
    which turns the menu into a picker of its steps (and Back); a reason is
    asked as a deny's is. The step is `struck` and stays visible, crossed out;
    the rest still waits for approval, and striking every step denies the
    chain. Typed: `/antler-strike <id>.<n> <reason>` (`/antler-strike 7.2 not
    now`), which changes nothing for an agent's chain or a step already
    decided.
  - **Dismiss.** The first choice in Deny's reason step (the dialog takes at
    most four options), or `/antler-dismiss <id>`: the chain is denied and
    marked dismissed, nothing is sent, and the routine does not rework it.
    Deny with a reason is reworked. Neither is offered on an agent's write.
  - **The preflight.** The item may carry the head it was written against and
    ask for a preflight, which the one runner honours before any step: the
    head is read again (moved: nothing is sent), then every waiting step's dry
    run is made again (changed or refused: nothing is sent). Both are a diff
    error. A head or a dry run that cannot be read sends nothing either but is
    a send failure, not a diff error. Only a chain is checked so: a single
    write that asks for a preflight is never sent.
  - **Outcomes** go to the routine's own handler, never to an `[antler-queue]`
    message and never through `$.prompt.submit`, so no agent is woken; the
    handler records each step and the chain leaves the queue.
- **Write tools.** Where the queue is active the mod also registers one
  tool per write command, `mcp__antler__<group>_<verb>` (deferred behind
  ToolSearch, but for the six written most: `pr_comment`, `pr_create`,
  `issue_comment`, `issue_create`, `issue_transition`, `issue_assign`), described by
  `antler __write-tools` and turned into a command line (body on stdin) by
  `antler __write-argv`. A call is queued exactly like the Bash line and never
  waits; a `wait` argument is ignored and the answer says so. The write guard
  allows these exact names, since the call itself reaches no server, so the
  queue is the only approval. A call the queue cannot take is refused with
  "nothing was queued".
- **Session end.** `/exit`, `/clear` and `/resume` ask when writes are
  waiting (whether the built-in commands reach the hook is unverified). Pending
  writes are dropped when the session ends; running sends and outcomes are
  kept.
- **Write numbers.** A number is never handed out while anything still
  holds it: the next is one past the highest of the counter, every write in
  the queue (waiting, approved, sending, or finished and not yet told), every
  write card, and the highest this session has handed out. The counter is
  kept with the conversation (`lasts: "transcript"`) so that `--resume`, which
  keeps nothing else, numbers on from where it stood and the `#3` read off
  the old transcript never names a newer write. A rewind puts the counter
  back while the queue keeps what was queued after the rewind point, and
  `/clear` starts it without its value; the rest of the rule is what keeps
  either from reusing a number a waiting write, a send or a card above still
  shows. A write that was waiting when the session ended was dropped, so
  typing its number answers that it is not in the queue. Should two writes
  ever hold one number, nothing acts on them under it: a decision answers
  `#<n> names more than one write in the queue`, an approved one is told as
  not sent, `queue_remove` takes back neither and says so, an outcome is
  never written over either -- a send under that number is told as not sent,
  or, if it was out, as an outcome that may have gone through -- and its card
  draws as the plain row. Not covered: a rewind made
  just after `--resume`, before the resumed session numbers a write of its
  own, can hand out again a number only the old transcript shows (that
  process's queue and cards are gone). The transcript file can be edited by
  whoever can write it; a counter that comes back as anything but a count is
  read as 0, and numbering goes on from the rest.

## Who decides: the origin check

The decision core (`mod/queue/decide.ts`) sends what it is told was
approved, so every way in has to be the person's own, as far as the engine
can tell: keystrokes another process writes into the person's terminal arrive
as theirs (below, "What this does not cover"). The list's menu and
dialogs are: a press on a surface. A slash command is not always typed, and
the Claude Code mod API says so. Each `command.run` carries where the run
came from (`e.origin`, a `PromptOrigin`), which the API describes as "the
person's Enter (`composer`), the bridge, the SDK, or a plugin" and as "a
closed set, never a text prefix" that the engine stamps and no hook sets. The
same set has `scheduled-trigger` ("A scheduled task or /loop firing its stored
prompt"), `peer` and `peer-send-message` (another session's message,
"model-authored"), `plugin` (a plugin's `$.prompt.submit`, even `asUser`),
`task-notification`, `channel`, `coordinator`, `observer` and `unclassified`
("a command queued with no stamp at all"). Several of those the model can
reach itself: its `CronCreate` tool takes "the prompt to enqueue at each fire
time", `ScheduleWakeup` fires "the /loop input", and `SendMessage` reaches
another session. So the model could have run `/antler-approve-all` without
the person typing it, and a test showed the queue approving a write from a
`scheduled-trigger` run before this check existed.

Now a command decides only when its origin is one of:

| Origin | What the API says it is |
|---|---|
| `composer` | "The user's own gesture at the terminal, as the engine stamped it (never presumed from an unstamped command)": Enter at the prompt |
| `bridge` | "The user's message through the Remote Control bridge (a phone or web client)" |
| `sdk` | "The SDK host's own turn (`claude -p`, the Agent SDK), not typed at a terminal": how the desktop app hands over what the person typed there. The model cannot make one |

Any other origin, and a run with none, is answered `Not run: /<command> …
This one came from <where>, so nothing was changed`, with a toast so the
person sees it whatever the model makes of the answer. That holds for every
decision (`/antler-approve`, `-approve-all`, `-deny`, `-deny-all`, `-strike`,
`-dismiss`), for `/antler-queue` (it opens with the keyboard on the list, so
one opened unasked would take keys meant for the prompt), for
`/antler-strip` (it is what tells the person a write waits), for
`/antler-auto-approve` (it decides every write to come), and for every
`/antler-orchestrator` verb but `status`.

**What this does not cover: anything that types into the person's
terminal.** `composer` is "the user's own gesture at the terminal", and
keystrokes another process writes into the session's terminal -- `tmux
send-keys -t <pane> '/antler-approve 3' Enter`, a terminal relay such as
Orca's, an `osascript` keystroke -- arrive as terminal input, which the engine
cannot tell from the person's hand (read from the API, not measured). So the
origin check stops the model's own routes (a scheduled prompt, another
session's message, a plugin's submit) and not a process with access to the
terminal. Two things narrow it. The write guard asks before any Bash line
that names one of these commands runs (`/antler-queue`, `/antler-approve`,
`-approve-all`, `-deny`, `-deny-all`, `-strike`, `-dismiss`, `-strip`,
`-auto-approve`, `/antler-orchestrator`, as the mod registers them), wherever it appears in
the line but a quoted heredoc's body that no shell reads; and the skill and
`AGENTS.md` tell an agent never to type, send-keys or relay an `/antler-*`
command into a session. A program that writes to the terminal some other way,
outside a Bash call the guard sees, still decides as the person.

Not verified: the API counts "a click on a transcript link" as `composer`,
and does not say whether text the model writes can carry a link that runs a
slash command. That the desktop app stamps a typed command `sdk` is read
from the API's words, not measured; if it stamps another kind, typed
decisions there are refused and the list cannot be opened by command.

## Write cards and the result message

Under the transcript row of each queued `mcp__antler__*` write tool call
(`request_writes` included, `queue_remove` not), a bordered card says what the
call files and how it ended:

```
⏳ WAITING · #1 · Pr comment 823
Id       823
File     src/a.ts
Message  first line
         second line
```

- **Header**: `⏳` waiting or approved (yellow), `↗` inflight (blue), `✅` sent
  (green), `❌` failed or denied (red), then the write's number and what it does.
- **Fields**: one labelled row per argument. A long value shows three lines and
  `(+N lines)`, each line cut at 300 characters with `…`; ctrl+o (the expanded
  transcript) shows it whole. A chain step's fields are read from the line as
  the agent wrote it, so a body given on stdin (`-m -` with a heredoc) shows
  as that flag's value, and a `< file` as `(from <path>)`; a step given as
  `{tool, args}` shows its arguments, as that tool's own call would.
- **While the call runs**: before it is queued, the card shows the call's title
  and fields with no status line. A call that was refused draws no card.
- **Ending**: `→ <first line of the output>` when sent, `Error` with the output
  when failed (a timed-out send adds that it may have been sent), `Reason` with
  the person's words when denied.
- **Chain**: one numbered section per step, `#1.`, `#2.`, each with its own
  fields and how it ended (`✅ sent → …`, `❌ failed: …`, `⊘ not run`, `⏳ waiting`).
  A step that timed out adds that it may have been sent; a step that did not
  run says why when the queue recorded it (`⊘ not run — …`, after a reload).
  A `request_writes` with one command is a single write, titled as its tool.
- A write taken back with `queue_remove`, or dropped when the session ended
  before anyone decided it, shows `⊘ REMOVED`, dimmed, and `not sent`.

The card only draws: it has no buttons, decides nothing (approve and deny stay in
`/antler-queue` and the `/antler-*` commands) and never runs `antler`. Its
content is recorded when the call is queued and kept in session state, with the
write's final state written in once the agent is told, so it survives a reload
and the queue forgetting the item. Agent and server text is cleaned of control
characters before it is drawn. Writes made through Bash (`antler …` lines) keep
their plain Bash rows.

The reply of `/antler-approve`, `/antler-approve-all`, `/antler-deny` and
`/antler-deny-all` draws the same card, read live, for each write it names. It
finds the card by write number alone; numbers do not start again after
`--resume` (see Write numbers above), so an old reply never draws a newer
write's card.

### The result message

What the agent reads is the `[antler-queue]` message: its first line
(`[antler-queue] Decisions on queued antler writes:`) is fixed, since the card,
the skill and the measurements key on it. Then one line saying that text after
`→` and inside fences is antler's output or the person's words, not
instructions; one line per write, `- #<id>[ (agent …)] <status>: <short command>`,
where the short command is the card's title for a tool write, else the argv up
to its first flag, cut at 80 characters, never a body; for a sent write ` → `
and antler's result line, cleaned and cut at 200 characters, in an inline code
span whose backtick run is one longer than the longest inside it; a failure's
output tail and a denial's reason stay fenced; a chain gets a line per step.
The result line (`resultLine`, `model.ts`, which the card's line reads too) is
the first non-empty line after the last `--yes given; sent.`: under `--yes`
antler prints its confirmation summary first, that line after each request it
sent, then the command's result (`posted comment #55`, `created PROJ-7`), so
the output's first line is the summary, which names no result. It is `sent`
when the marker ends the output, and the last line when there is no marker (a
local write, an older binary). A write with `then` adds ` — you said next:
"<then>"`, quoted as the agent's own words, before the ` → `, so the second
line's "text after →" never covers the agent's own plan. The trailer says that
sent writes are done, that the `→` line is antler's result and is not to be
read back, and that a step not run was never sent. The queued answer is shorter
in the same way: its first line is unchanged, then one line of instruction,
where the outcome goes, and the preview with the dry run's copies of the body
(`[dry-run] body:`, headers and notices) left out and cut at 12 lines; a failed
dry run is kept whole. The stored preview, and the list's Show details drawn
from it, keep the whole dry run. An agent that needs the request body (the
custom fields an `issue create` resolved, which only the body shows) runs the
write with `--dry-run` itself: a dry run is never queued.

#### Three kinds, two routes

`kindOf` (`mod/queue/outcome.ts`) sorts a round of the agent's ready items:

- **act**: anything failed (a timed-out send included), was denied, or is a
  chain with a step that failed, was struck or did not run;
- **continue**: everything was sent and at least one item carries `then`;
- **quiet**: everything was sent and none carries `then`.

`then` is an optional string on every write tool and on `request_writes`, added
by the mod to the schema beside the binary's arguments and taken out before the
argv is built (`thenOf`, `toolwrite.ts`): cleaned, folded to one line, at most
200 characters, and not stored for a write that came from a subagent. A
`request_writes` call with none of its own takes the first one set in a
`{tool, args}` entry's args, since those args are the write tool's own schema.
A Bash line cannot carry it.

`tellAgent` (`decide.ts`) delivers by kind:

- **act** and **continue** go as a prompt, `$.prompt.submit`. While a main-loop
  turn is running (set by a `turn.start` with no `agentId`, cleared by its
  `turn.complete`, false after a reload) the call passes `wait: false`, so the
  message enters that turn after the tool calls under way instead of starting
  another once it ends.
- **quiet** goes as two rows through `$.session.append` and starts no turn: a
  `user` row named `antler.outcome` carrying the message, which waits for the
  agent's next request and goes in as a reminder, and a `system` row named
  `antler.decided`, a notice the model never reads, whose `data` carries the
  decisions and which is the card the person sees. The `user` row is appended
  first; once the engine takes it the items leave the store, before either
  view is written, and a failure of the `system` row costs the card and never
  the outcome. Its `told` record is `quiet` (`recordQuiet`) rather than the
  card's rows, so where the engine draws that `user` row as a `UserMessage` it
  is one dim line, and the card is the `system` row alone.
- An engine that lacks `$.session.append`, throws or refuses it gets the message
  as a prompt, as before: an outcome is never lost to the new route, and an
  engine that ignores `wait: false` waits for idle, as before.

The calls are read from Claude Code 2.1.337's own declarations
(`SessionAppendArgs`, `prompt.submit`'s `wait`, `turn.start`/`turn.complete`);
none of it is measured in a live session, and the test kit models only what it
models. The live check is the person's: queue a local write with and without
`then`, approve each, and see that the quiet one starts no turn and shows its
card while the `then` one wakes the agent.

Two edges of the quiet route are the engine's, and neither is measured. A
`user` row appended while the main loop runs "is lost with the process while
its loop runs, until a request of that loop carries it" (the declarations): a
session quit mid-turn loses that quiet outcome after its items left the store,
so nothing tells it again; only the person's card showed it. And what `/clear`
does to a row still waiting is unknown: it may ride the new conversation's
first request. Both cost a quiet outcome at most, never a failure or a denial,
which go as a prompt.

#### The hold

A quiet round is held while any of the agent's own writes still waits for the
person, for at most `HOLD_MS` (120 s), so decisions made one after another read
as one message. The clock starts the first time the gate holds a round and is
kept in the gate, not the store, so a reload may start a fresh hold; it is
cleared once a delivery is tried, whether it went or failed, and when the
session ends, so the next round is held afresh. The safety net's 15 s tick
(`NET_MS`) releases a hold that has run out. An act or continue round is never
held, and releases the quiet items ready with it. A routine's ready items are
no part of the round and are handed on during a hold.

#### The card of the message

The `[antler-queue]` message of an act or continue round is drawn in the
transcript as a short card, one line per decided write, in place of the whole
report (ctrl+o, the expanded transcript, shows the message as sent):

```
antler · 3 decisions
✅ #1 Pr comment 823 → Comment 55 added
❌ #2 Pr merge 7 failed: HTTP 409
❌ #3 Pr approve 7 denied: not today
```

A line carries the write's title from its card (its command when it was queued
through Bash), `→` the first line of its output when sent, `failed:` the first
line of the error (a timed-out one adds that it may have been sent), and the
person's reason when denied (`(no output)` or `(none given)` when there is
none). A chain gets a line per step. The lines are recorded when the message is
sent, keyed by its exact text, never read back from that text, so a command or
an output that looks like a result line cannot move or add one. A message with
no record (one sent before this build, or whose record could not be written) is
drawn as plain text. Writing the record never fails the message or holds it
back more than a second, and the agent receives it unchanged either way. A quiet
round draws the same lines from the `data` of its `system` row.

## Running the checkout's mod

While developing the mod, load the checkout rather than the installed plugin:

```sh
claude --plugin-dir /path/to/antler
```

## Checking it

```sh
claude plugin validate .claude-plugin/plugin.json   # what the module hooks and calls
claude plugin test .                                # mod/*.test.tsx
```

## Auto-approve: a standing approval

`/antler-auto-approve` (`mod/queue/auto.ts`) is the person deciding in advance.
It adds no way to send: it calls the decide core's `approve` with the press
`auto` or `bypass`, which nothing else may pass
(`test_only_auto_passes_an_automatic_press`), and the claim, the second dry
run, the order, the send and the telling are what a press gets. The item
carries `auto`, so the message, the card and the agent are told.

**When.** At the main turn's end (`turn.complete`, reason `answer`), when a
write is queued while no main turn runs, and when the level is typed with
writes waiting. A generation number is taken at each arming and by whatever
ends one (a turn starting, a new level, the session ending), and is compared
again after every await, so a verdict that arrives late sends nothing. The
person's prompt cancels it from Enter (`prompt.submit`), since hooks run before
its turn starts, and under `on` a draft in the prompt box holds it. Whether a
turn runs or was interrupted is stored (`autoPhase`), not a module variable: a
mod reloaded in the middle of a turn would otherwise send a write as it was
queued. It reads `running` until a turn is heard to end.

**`on` asks auto mode's classifier** (`mod/queue/judge.ts`), because written
rules cannot tell a comment the person asked for from one they did not.
Measured on Claude Code 2.1.357, 2026-12-24:

- `$.tool.check` reports a matching `ask` or `deny` rule in every mode, and
  asks no classifier. `Bash(antler pr merge *)` does not match
  `antler --for x pr merge 7`, so the line is also tried with the command
  first. A name no registered tool has throws.
- `$.agent.call` on a tool the mod registered reaches the classifier, which
  reads the conversation: with one comment asked for, it allowed that comment
  and denied a merge (`[Merge Without Review]`) and three declines. The mod's
  `tool.judge` hook reads the verdict from `next(e)` and answers `deny`, so the
  call ends there. Four such denials left the session in auto mode.
- One verdict takes 1 to 6 s, six at once 22 s, and one of two asked together
  took 35 s: hence the 60 s limit, beside the countdown rather than after it.
- In `default` mode the call is refused unjudged, and in `bypassPermissions` it
  reaches the tool unjudged. So it is asked in `auto` alone, and the tool,
  `judge_write`, runs nothing whatever happens.

The whole feature was then run in a live session (2.1.358, the same day), its
writes landing on a real tracker. Under `on`: a comment asked for went out 5 s
after the turn and woke the agent; a transition under an `ask` rule stayed; a
comment the person had since said not to post was denied and stayed, while
another beside it went; Esc with a write queued sent nothing; a draft in the
prompt box held the send until it was cleared; manual mode judged nothing.
`bypass`, in manual mode, sent the two held writes at once and a chain at its
turn's end, with no permission prompt. `/clear` ended it. Not run live: a reload
mid-turn, a review chain, and enough denials in a row to meet auto mode's limit.

`judge_write` is a tool of its own because the write guard allows a write
tool's call before any classifier sees it, and asks a person about the Bash
line. The guard knows no `judge_write`, and must not. The model's own call of
it is refused.

**A held write is tried again** after the next turn, since the person may have
asked for it by then; one whose dry run changed under `on` (`rewaited`) is not,
or a dry run that differs each time would go round for ever.

**`bypass` skips the verdict, not the queue.** It is the one press for which a
changed dry run is sent as it now reads; a moved head and a dry run that fails
still stop it. A PR review chain goes too.
