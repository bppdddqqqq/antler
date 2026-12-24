# PR review: the orchestrator

> **Experimental.** The orchestrator is young and off until you turn it on.
> The first time you do on a machine, it says so, and what it does to your
> things:
>
> - **It fetches into your clone.** Each review runs `git fetch` in the clone
>   it reviews from, into remote-tracking refs (`refs/remotes/origin/<target>`,
>   `refs/remotes/pr/<id>`) and pins `refs/pr-review/<id>`; never your branches
>   or your working copy.
> - **Its agents read your Claude memory folders** for that clone's project
>   (`~/.claude/projects/<project>/memory`), beside the files of their task.
> - **It spends while it is on.** Every tick runs two agents (a reviewer, then
>   a verifier) for each pull request waiting on you, on this session's own
>   model unless the settings below name another; `status` says what a tick
>   costs.

## What it does

You make one Claude Code session the **orchestrator**. Every few minutes it
finds the pull requests waiting on your review, has a fresh reviewer agent
and a fresh verifier agent review each, and puts the result in your
[write queue](write-queue.md) as one chain: a summary, replies, inline
comments. **Nothing is posted until you approve it there** (or have said
`/antler-auto-approve bypass`, which sends reviews too; `on` never does). It runs on a
timer in code; the session's own model is never woken for it.

It needs the antler plugin (see the README) and a clone of each repository it
reviews.

## Starting it

In a clone of one of your organisation's repositories, in a Claude Code
session you are willing to give the job to, type:

```
/antler-orchestrator on
```

`on` makes this session the orchestrator for the organisation `antler
context` resolves here (or name one: `/antler-orchestrator on <org>`), and
starts its first pass at once. It answers with what that pass will review,
and which pull requests it skips because it has no clone for their
repository. It reviews this clone's repository from this clone with nothing
set up first; for every other repository, add its clone to the
`PR review: clones` setting (below), as `<repo>=<path>`.

There is one orchestrator per machine. Turning it on in a second session
asks whether to take the role over from the first.

## What it asks of you

**Decide each review** as it arrives in `/antler-queue` (or by typing):

| Choice | Does |
|---|---|
| **Approve** | posts its steps in order, after checking that the pull request has not moved since it was reviewed |
| **Strike** (`Strike from #7`, or `/antler-strike <id>.<n> <reason>`) | crosses out one step, which is never sent -- a reply's unresolve and resolve go with it -- and holds back the summary; the rest still waits for you, and the struck step goes back to the reviewer with your reason. Striking every step is a deny |
| **Deny**, with a reason | sends the whole review back to the reviewer |
| **Dismiss** (first choice in Deny's reason step, or `/antler-dismiss <id>`) | ends that round: nothing is sent, nothing is reworked, and the pull request is skipped until a push or a new reply |

What goes back to the reviewer comes back as replacements, checked by a
fresh verifier and queued as a new chain for you to decide, as long as the
pull request has not been pushed to meanwhile. A pull request is reworked at
most twice, and a review that fails twice is given up, each until the next
push; the line above the prompt says `failed twice`.

`/antler-orchestrator approve` approves every review waiting in this
session's queue at once. An agent's own writes are never among them.

**Tune it** in the plugin's settings (Claude Code's config menu; a change
reloads the mod):

| Setting | Default |
|---|---|
| `reviewEveryMinutes`: the interval between ticks (at least 1) | 15 |
| `reviewQuietMinutes`: a pull request is reviewed once nothing has happened on it this long (0 reviews at once) | 15 |
| `reviewerModel` / `reviewerEffort` | `inherit` / `default` |
| `verifierModel` / `verifierEffort` | `inherit` / `default` |
| `reviewClones`: `repo=path` pairs separated by commas, `~` allowed. Not needed for the repository whose clone `on` ran in; one named here wins over that clone. A repository with no clone is skipped, and `status` says so | empty |
| `reviewSkills`: skills preloaded into both agents, separated by commas: `<plugin>:<skill>` for a plugin's (an organisation's conventions skill is `org-<name>:org-<name>`), a bare name for one of your own in `~/.claude/skills` | `antler:reviewing-a-pull-request` |

A model is `inherit` (the orchestrator session's own model), an alias
(`haiku`, `sonnet`, `opus`) or a full model id. Efforts are `low`, `medium`,
`high`, `xhigh` or `max`, or `default`, which names none. A tick costs two
agents per pull request it reviews, one after the other, and both again for a
rework.

## Watching it

- **The line above the prompt**, in the orchestrator session, refreshed once
  a minute: `PR review · #1210 reviewing (delta, 2 of 5) · next 14:15 · 2
  waiting · #1198 failed twice · offline`. A problem that stopped the routine
  is said there (`stopped: …`). In every other session it shows nothing while
  the orchestrator runs, and `PR review stopped · its session closed ·
  /antler-orchestrator on` once that session closed, was cleared, or crashed.
- **The transcript**, as notices its model never reads, each starting `PR
  review: `: how many pull requests a tick will review and skip, each review
  as it starts and ends (`queued with 3 comments → /antler-queue`, `nothing to
  raise`, `failed: …`, `offline`), and the next tick's time. A tick with
  nothing to do says nothing.
- **`/antler-orchestrator status`**: the organisation, the clone it took, the
  next tick, what runs now, each pull request's state and why one is skipped,
  what was sent and struck, and what a tick costs, as an estimate.
- **`/antler-orchestrator now`** runs a pass at once, as a tick would;
  **`/antler-orchestrator review <repo> <id>`** reviews one pull request now,
  whatever the quiet threshold says.

## Stopping it

```
/antler-orchestrator off
```

`off` stops the timer and withdraws the reviews still waiting in this
session's queue; a review you already approved finishes sending. Closing the
session stops it too, and every other session's line says so.

## What it never does

- **It never posts without you.** It only queues; every post goes through
  your approval in the write queue, given in advance only by
  `/antler-auto-approve bypass`, and an approved review is checked against
  the pull request's current head before anything is sent.
- **It never touches your branches or your working copy.** It fetches into
  remote-tracking refs and `refs/pr-review/<id>`, local only, never pushed.
  Its agents read code through git, and may run one read-only git command at
  a time; they cannot read your working copy or what you have staged, and
  write only their own review files.
- **It never takes an order from anything but you.** Every verb but `status`
  counts only when you typed it (see [Who decides](write-queue.md#who-decides)):
  an agent never runs the command, and one that came from a scheduled prompt,
  another session or a plugin is answered `Not run`.
- **It keeps pull request content out of your repositories**: everything it
  writes is under `~/.local/state/antler/review/`.

How it decides what to review, how a round is reworked or retried, and what
its agents are allowed is in
[docs/architecture/orchestrator.md](architecture/orchestrator.md).
