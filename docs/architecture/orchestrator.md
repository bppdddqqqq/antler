# The orchestrator: how PR review is built

`docs/orchestrator.md` is the person's page: how to start it, what it asks of
them, how to stop it, what it never does. This page is the design behind it,
for whoever changes `mod/review/`.

A Claude Code mod (`mod/review/`, beside the write queue in `mod/queue/`). The
person makes one session the orchestrator; it runs background routines on a
timer, and PR review is the only one. Code runs the loop (the timer,
discovery, the decisions, the agents, the head checks, the queueing, the
bookkeeping); the orchestrator session's own model is never woken for it. The
routine only queues, and the queue's one gate still sends.

## The command, verb by verb

`/antler-orchestrator on [org] | off | status | now | review <repo> <id> | approve`

**`on [org]`** makes this session the orchestrator for one organisation
(default: the one `antler context` resolves here) and starts its first pass
at once, reviewing every pull request already waiting; the timer then ticks
every interval from `on`. The first time on a machine its answer leads with
the notice `docs/orchestrator.md` quotes (`ON_NOTICE` in
`mod/review/orchestrator.ts`), kept as said in the plugin's store.

Its answer says that it is reviewing now and what that pass will review. The
pull requests skipped because no clone is set for their repository are one
line, naming the `<repo>=<path>` to add to the `PR review: clones` option;
`status` keeps each one's reason. It ends with what happens next: each review
is said in the transcript as it starts and ends, and each finished one waits
in `/antler-queue`, nothing posted before the person approves it.

If a review from before still runs in the session (`off`, then `on` again),
the first pass is the next tick instead, and `on` says so. A reload resumes
the timer without a pass at once. If another session holds the role and its
heartbeat is fresh, it asks whether to take over.

**Which clone it reviews from.** Run in a clone of one of the organisation's
repositories -- the `repo` `antler context --json` names, from the clone's
`origin` -- it reviews that repository from that clone, with no setting to
make first: the marker keeps the repository (by its last segment, as the
routine names one) and the clone's top level. A clone `reviewClones` names for
that repository wins, as the person's deliberate choice (a clone kept apart
from their own work, say), and `on` says which clone it reviews from.
Elsewhere, for another organisation, or in a clone whose git config names its
working tree (a submodule checkout, which every round would refuse), it takes
no clone and says why, and only `reviewClones` are reviewed.

**`off`** stops the timer and withdraws the review chains still waiting in
this session. A chain already approved finishes sending.

**`status`** says the organisation, the clone `on` took (if any), the next
tick, what runs now, each pull request's state (decided head and mode, round,
the chain's state, failures and rework rounds against their limits, why it is
skipped), the record by tag (sent / struck), the cost per review and today,
always as an estimate, and what a tick costs: how many agents, on which model
at which effort.

**`now`** runs a full pass now, as a tick would: discovery, then every pull
request it finds to review. Like `review`, it is refused while a review is
running, and in a session that is not the orchestrator. A pass with nothing
due says nothing in the transcript, so its answer points at `status` for why.

**`review <repo> <id>`** reviews that one pull request now, ignoring discovery
and the quiet threshold. It is refused while a review is running.

**`approve`** approves every review chain waiting in this session's queue in
one act, through the queue's own approval (the claim, the one runner, each
chain's preflight), and answers as `/antler-approve` does, one line per chain.
An agent's own writes are never among them. In a session that is not the
orchestrator it says which session's queue the reviews wait in.

**One orchestrator per machine.** The session that lost the role finds a
marker that is not its own at its next heartbeat and acts as `off`. A run
that did not come from the person's own prompt (a prompt the model scheduled,
another session's message, a plugin) is answered `Not run` and changes
nothing, every verb but `status`. Keystrokes another process writes into the
session's terminal reach it as the person's own, so an agent never types,
send-keys or relays it either, and the write guard asks about a Bash line that
names it (see [Who decides](write-queue.md#who-decides-the-origin-check)).

## Fixed in code

A failed review counts one failure on its head and two end it; two rework
rounds per head; a send that failed for a reason not the review's is queued
again twice; an agent is given 45 minutes; the heartbeat is refreshed every
minute and the marker reads as stale after 180 seconds
(`MAX_FAILURES`, `MAX_REWORKS`, `MAX_RETRIES` in `mod/review/decide.ts`,
`AGENT_TIMEOUT_MS` in `agents.ts`, `HEARTBEAT_MS` in `orchestrator.ts`,
`STALE_MS` in `store.ts`). The settings' defaults spend what the session
already spends; an opus reviewer at `xhigh` with an opus verifier, the
defaults before, is a setting away.

## The state directory

`~/.local/state/antler/review/`: it holds decisions, so it is state, not a
cache, and it is outside every repository. Pull request content lives here and
never in a work repository.

```
orchestrator.json                the marker: session, organisation, heartbeat, endedAt
<org>/
  state.json                     per pull request: decided head, mode, failures, rework
                                 rounds, the queued chain, the reviewer agent
  prs/<repo>-<id>/
    history.jsonl                every comment's outcome, by tag
    round-<n>/
      pr.json comments.json      inputs, written by the code
      range.json interdiff.patch head, base, mode, files, overlap (the patch: delta only)
      batch.json                 the reviewer's batch
      verified.json              the verifier's batch: what is queued
      rework.json retry.json     what goes back to the reviewer; steps to send again
  shared/
    overlap.json                 open pull requests sharing files
    notes/<repo>-<id>.md         a reviewer's notes for other reviews
  logs/review.log
```

The reviewed head is also pinned in the person's clone as `refs/pr-review/<id>`,
local only, never pushed.

Every file here is written whole or not at all: to a file of its own beside
it, then renamed over it, so another session never reads one half written and
a crash never leaves one that every later read refuses. A file more than one
session changes (`state.json`, a history, a rework file) is read, changed and
written again only if no other session wrote it in between; one that did is
changed again on what it wrote, and after three tries the change is given up
and said. The marker is the role's lock: every session writes it only at the
version it read it at (Claude Code's compare-and-set for a file, which
sessions take turns at), so a take-over, a heartbeat, an `off` and a session's
end that cross cannot both land, where the engine gives a version. It is not a
guarantee that two sessions never both hold the role: Claude Code's API says a
version can repeat after a plain write of as many bytes within one tick of the
volume's clock, and where a hook answers without a version the marker is
written unconditionally, as it was before the lock. A take-over the person agreed to is made
again if the holder's heartbeat moved the marker while they were asked; one
that finds a third session took the role meanwhile changes nothing and says
which.

## What a tick says as it goes

A tick that has work says so in the orchestrator session's transcript, as
notices (`$.ui.log`) that never reach its model, each starting `PR review: `:
one line naming how many pull requests it will review and how many it skips,
by why (`2 pull requests to review; 1 skipped: 1 with no clone set (api)`);
one as each review starts (`reviewing web #1229 (1 of 2)`) and one as it ends
(`queued with 3 comments → /antler-queue`, `nothing to raise`, `failed: …`,
`dropped: …` when it moved or could not be read, `offline`); a rework says
the same as it starts and ends; and a summary with the next tick's time. A tick
with nothing to do says nothing, so a skip is never repeated every tick there;
the log (`logs/review.log`) keeps each skip once per head. A pull request whose
review the last tick dropped at the same head (a fork's branch that origin
lacks, say) is still tried each tick, but quietly: not counted, and dropped
again it says nothing until a push; any other ending is said. Server text is
cleaned to one line.

## What a tick does

1. Discovery: `antler status` for reviews waiting on the person, not draft,
   quiet long enough, oldest first. One pull request at a time; a tick that
   finds a review still running is skipped.
2. The mode, from the head of the last round the person decided: `full`;
   `delta` (an interdiff of the net change, when the decided head is an
   ancestor of the new one); `replies` (new replies by others in threads the
   person started). Skipped: a chain still waiting at this head, a dismissed
   one until a push or a reply, two failures or two rework rounds on the head
   until a push.
3. Fetch into the clone (remote-tracking refs and `refs/pr-review/<id>` only,
   never the working copy), prepare the round directory, run the reviewer, then
   the verifier, checking the head again after each and before queueing. A
   moved head discards the round: nothing is queued and the next tick reviews
   the new head.
4. Queue the chain: summary first, then replies (a thread's one unresolve before
   its first reply, its one resolve after its last), then inline comments, each
   a write-tool call with its dry-run preview. Each waiting chain's head is checked on every tick; a moved
   one is withdrawn.

A network or auth failure stops the tick and changes nothing: no
failure is counted, nothing is queued, the line says `offline`. It is told by
the program's own words for it and nothing else: antler's `host unreachable`
(exit 3), a rejected token, `HTTP 403 from`, or an SSO portal answering with
HTML; git's own network lines (`Could not resolve host`, `Connection refused`,
a connection that timed out, `Network is unreachable`). A path, a branch or a
line number that spells `tls` or `401` is not the network's. A step whose dry
run is refused as the chain is queued is the reviewer's mistake only once the
head, read again, is still the one reviewed: a read that cannot reach the
server makes the tick offline, and a head that moved drops the round. A reload
in the middle of a review discards the round without counting a failure.

## Rework, retries and failures

- **Rework.** What the person struck (with the held summary), a review denied
  whole, and a comment the server refused when it was queued go back to the
  reviewer with the reasons, if the head has not moved: to the round's reviewer
  if this session still has it, else a fresh one seeded from the bucket. It
  writes replacements only, a fresh verifier checks them, and they are queued as
  a new chain. At most two rework rounds per head.
- **A diff error** is a preflight that found the head moved or a step's dry run
  changed: nothing was sent, and the round was for another version. It counts
  one failure on its head and the pull request is reviewed again by a fresh
  reviewer. A retry's diff error sends that retry's unsent comments back as
  rework, not the whole pull request again.
- **A send failure** after the preflight (network, auth, a server error) is not
  the reviewer's to fix: the steps that failed or never ran are queued again,
  at most twice. A step whose send may have gone out (it timed out, or a reload
  cut it off) is never sent again. A summary that posted is not posted twice.
- **A review that fails** (no valid batch, an error, the time limit) counts one
  failure on its head; two end it until a push, and the line says `failed
  twice`. The person deciding a round starts the count again.

Outcomes of a review chain go to the routine, never to an `[antler-queue]`
message and so never wake the agent: each comment is recorded in
`history.jsonl` (sent, struck with its reason, failed) and the chain leaves the
queue. An approved chain that fails is told in a notification naming the pull
request and the comments that did not go, and why (the pull request changed,
or the send failed); so is a send to make again that is given up because the
pull request moved or closed. The notification is not waited on: delivery
waits on the routine's outcome handler.

When the role leaves a session, each review chain this session still holds is
marked taken (approved, being sent, or decided and not yet recorded: never
queued again) or released (withdrawn unsent: queued again by the next
orchestrator). A chain queued as the role leaves is checked once it is
recorded, and withdrawn and released, or marked taken, the same way. A
session that crashes marks neither; its chain is discarded and the pull
request is reviewed afresh. The session that took a chain records its outcome
whatever its session id has become since (a `/clear` gives it a new one). One
it has not recorded three minutes after it was marked taken (the session
closed mid-send) is taken as decided at its head, logged, and told once; if
that session's sink runs after all, it still records the chain whole. A round
whose rows `history.jsonl` already holds is never queued again: it was
decided, whatever the state says.

## The preflight

A review chain carries the head it was written against and asks the one runner
for a preflight. Before any step is sent the runner reads the pull request's
head (moved: nothing is sent), then repeats every waiting step's dry run (one
that changed or was refused: nothing is sent). A pull request's `pr comment`
dry run names no commit, so without this a push that leaves the lines
anchorable would post comments against code they were not written for. A head
or a dry run that cannot be read is a send failure, not a diff error: it says
nothing of the version the review was for, so it does not discard a good review.
The chain stays approved throughout, so nothing can strike, dismiss or withdraw
it meanwhile.

## What the review agents may do

Their `tools` list cannot narrow Bash, so the mod's own tool hooks
(`mod/review/gate.ts`), matched on the agents the routine recorded, do. Anything
not named is denied with a reason the agent reads:

- `Read`, `Grep` and `Glob` with an absolute path under the pull request's
  bucket, the shared folder, the loaded skills and the person's memory folders
  for the clone's project, never the clone: its working copy is not the pull
  request, so code is read through git (`git show <commit>:<path>`).
- One read-only git command in Bash (`diff`, `show`, `log`, `grep`, `merge-base`,
  `rev-parse`, `ls-tree`, `cat-file`), with no pipe, redirect, `;`, `&`, `$`,
  backquote or unquoted glob, no `..` in a path and no file outside the
  repository. The agents run in the clone's git directory (`git rev-parse
  --absolute-git-dir`; a linked worktree's is under its main clone's
  `.git/worktrees/`), where git has no working copy: a read that names no
  commit (`git grep x`, `git diff`) fails there rather than reading the
  person's files, and a read of the index (`--cached`, `--staged`, `:<path>`),
  which holds what the person staged, is refused. A clone whose git config
  names its working tree (`core.worktree`, which every submodule checkout
  sets) is refused before any agent starts, since git would find the working
  copy from its git directory too: set a plain clone for that repository.
  Options that can run a program or write a file are refused
  (`GIT_REFUSED_LONG` in `mod/queue/cli.ts`, the one list for the gate and the
  routine's own git reads).
- antler's read tools.
- `Write`: the reviewer only `batch.json` of its round and its own notes file;
  the verifier only `verified.json`.

## Checking it live

Everything that sends nothing can be tried on real pull requests: discovery, a
full review queued, strike, deny, dismiss, the rework coming back, a push while
a chain waits (withdrawn, then a delta). Approving a review is a real send and
belongs on a test project of your own, using `/antler-orchestrator review
<repo> <id>` on a pull request there: approve, strike one comment and approve,
and push between queueing and approving to see the preflight refuse.

```sh
claude plugin test .          # mod/*.test.ts[x]
python3 -m unittest discover -s tests -t tests
```
