---
name: reviewing-a-pull-request
description: 'Use when reviewing one or more pull requests — before drafting the first inline comment or summary, before dispatching per-PR review agents, and before posting anything with `antler pr comment`. Also for merge-order warnings between overlapping open pull requests. Applies to any code host; your organisation''s own skill carries the repositories and conventions in scope. Trigger on "review this PR", "review the open PRs", "what''s wrong with #918", "post the findings", or drafting a review of somebody else''s change.'
---

# PR review comments — the shape the team asked for

Reviewers here parse a review **by hand, one item at a time**. Team feedback, 2026-09-03:
the reviews were correct but too long to triage — the volume itself invites pushback on the
review instead of on the code. Every rule below trades prose for triage speed.

Calibrate length against `references/worked-examples.md`.

## 0. Several PRs: one agent each, you orchestrate

Fan out — **one subagent per PR, dispatched in a single message** so they run in parallel.
Each reads its own diff and returns only the finished review text: a `--full` diff costs
tens of thousands of tokens, a review is ~300 words, so the diffs never enter your context.

**Compute the overlap centrally first.** A per-PR agent cannot see across PRs, and N agents
deriving the same file lists is N× the cost for an answer none of them can reach.

```sh
antler pr list                       # PRs in scope
antler pr diff <id> --repo <repo>    # file list only — cheap
```

Intersect the lists; each agent's prompt carries **its own overlap slice**.

**Agents are read-only, and every prompt says so.** They return text and never run
`antler pr comment`. Posting is one gate, held by you: per `antler`'s write rule, the person's approval comes through the queue, or failing that a yes in chat.

**Orchestrating is what you do with the results:**

| Signal across reviews | Action |
|---|---|
| Two agents flag the same shared file | One finding, on the PR that introduced it; the other gets the merge-order line. |
| Incompatible fixes proposed to one file | Neither posts as-is — settle the composition, say it in both. |
| Like findings tagged differently | Normalize. §2's test decides, not whichever agent felt strongest. |
| A platform-level cause | One ledger entry, written once by you. |

Act on each review as it lands. When one turns up a fact that changes another, re-dispatch
**that** agent with the fact rather than editing its output yourself.

## 1. Before drafting: four lookups

**Known traps.** Before explaining any server contract, generated model, or framework
behaviour, check it isn't already established in the project's memory index:

```sh
repo=$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")   # the main clone, also from a worktree
grep -i "<subsystem>" "$HOME/.claude/projects/$(echo "$repo" | tr '/.' '--')/memory/MEMORY.md"
```

A hit **replaces** the explanation: `🚫[blocker] **Request bypasses toWireScheduleRequest**`
then `Known 500, see #911/#921.` Re-derivation is what makes a review long. Write back afterwards only when
a cause is platform-level: *would the next PR, by a different author, hit this?*

**Overlapping PRs.** On an overlap the merge-order warning is the **first line of the
summary**, tagged 🚫, naming which PR lands second and what it must keep. Recompute every
review — #921 was a real hazard against #911 and a no-op branch once #911 landed. A
remembered conflict is a wrong conflict.

**The PR as it stands.** Review the fetched head and name its short SHA on any line that says
you verified something. Then read `antler pr comments <id>`, every reviewer's threads, before
drafting. A finding already raised gets a reply in that thread, not a second one. A finding
that contradicts another reviewer's open suggestion links that comment, and you reply in
their thread with a link back, so the author sees the conflict from both sides. Authors
name conflicting direction from several reviewers as the worst part of a review, and one who
follows a single reviewer silently breaks what the other asked for.

**The premise's source.** A 🚫 or ⚠️ that rests on a backend default, a payload shape or an API
capability cites where that fact comes from: the API spec, a payload captured from a real
environment, the contract doc. A seeded mock, a code comment or a generic spec example is not
that source. UI intent comes from the design file; scope from the ticket, the PR description
and the target branch. Look the source up when you can reach it; only when you can't is
the finding a ❔ in the §7 shape. An unchecked premise
is what authors refute most often, and pushback that cites the real source ends the thread
on the reviewer's mistake.

## 2. Every comment opens with a tag

| Tag | Word | Means | What the author owes you |
|---|---|---|---|
| 🚫 | `[blocker]` | **must fix** | Change the code or refute it. Nothing merges over it; the review requests changes. |
| ⚠️ | `[important]` | **should fix** | Fix it in this PR, or reply with the reason it waits (a TODO naming a ticket key, not an intention). Does not hold the approval. |
| ❕ | `[nit]` | **nice to have** | Style only. Take it or leave it; no reply owed. |
| ❔ | `[question]` | **needs an answer** | A reply, not a change. Grounds context for the next round. Never a blocker in disguise. |

**↪️ side** is a modifier, not a fifth tag: the finding is real but not this PR's doing (code the
diff does not touch, out of the ticket's scope, already on the base branch). Prefix the base tag and add
`side` to the word: `↪️🚫[side blocker]`, `↪️❔[side question]`. The base tag is decided by the
same test below; the modifier only removes the obligation. A side finding never blocks, never takes
`--blocker`, and closes on any reply. An out-of-diff site goes in its own ↪️ comment or nowhere;
folded into an in-diff finding, it reads as part of the ask and the PR grows past its ticket.

One finding, one tag, tag first. `--blocker` on `antler pr comment` for 🚫 only.

**The tag is one test, not how much the code offends you.** Ask in order, stop at the first yes:

1. **🚫** Can you name an input on a shipping path *and* the wrong thing the user then sees (or
   the data lost, the request failed)? Both go in the comment. The path is the caller that
   sends that input today; a type or schema that merely admits it is ⚠️.
2. **⚠️** Can you name a concrete cost, short of a user-visible bug today: a plausible input no
   current caller sends yet, an error swallowed, new logic with no test, a layering or convention
   break the team enforces, duplication that will drift? Name the cost in the comment.
3. **❕** Is the only argument taste or readability, with behaviour and maintenance equal either
   way? Naming, ordering, a terser form.
4. **❔** You cannot tell without the author: intent, a contract, a value's origin.

Describing the code instead of the outcome is what makes tags drift between reviews. When ⚠️ vs ❕
is close, ask whether you would raise it again next round if ignored: yes → ⚠️, no → ❕.
Two signs the answer was ⚠️ all along:

- The ❕ needs a sentence about its consequence.
- You are re-raising a ❕ the author left as it was. Re-raise it as ⚠️ and say the tag moved.

If your approval waits on a finding ("fix these and it's approvable"), it is 🚫, not ⚠️: name
its trigger, or approve without it.

## 3. The review is exactly two things

One summary comment, and N tagged inline comments. No "things I checked that were fine", no
restating the diff, no framing paragraph, no praise sandwich. Untagged means not in.

## 4. The inline comment recipe

```
<tag>[<word>] **<tl;dr: what is wrong, ≤10 words>**       first line, alone
<trigger → outcome>                                        one sentence, omit if the tl;dr implies it
<fix, imperative>                                          one sentence, or ≤5 lines of code
<evidence>                                                 only for a reproduction you ran
```

For example:

```
🚫[blocker] **PUT wipes every field it does not send**
Saving the profile sends `PUT /users/{id}` with only `email` → name and roles are cleared.
Send `PATCH` with only the changed field.
```

The tl;dr names the finding at the identifier or the outcome, never the area ("contacts issue").
It is what a reader triages from the thread list, so it must stand alone.

**A fix you suggest is a change you request.** Before it goes in slot 3, grep its other call
sites; a suggested fix that breaks a sibling becomes next round's blocker. Grep every "never",
"nowhere" or "neither caller" claim the same way. **Measure before you ask:** a fact you can get
yourself (a call against a real environment, a row count, a computed style) goes in as evidence
at the tag it earns, not as a ❔ the author has to answer.

**One sentence per slot** — countable as you write; ≤60 words across slots 1–3 is the check
afterwards. Two leaks put the fourth sentence in: an **opening framing sentence** ("Neither
guard does what it looks like") when slot 1 is already the finding, and a **second
supporting fact** on slot 2, which belongs in evidence, its own comment, or nowhere.

## 5. Cluster by pattern, not by line

Cluster when ≥2 findings share one root cause or one fix. Name it by the **invariant
broken** — "renderCell overrides drop the grid's built-in cell behaviour", not "highlight
missing" + "testid missing". Explain once on the most representative line; other sites are
bare `file:line` in that same comment. Highest severity wins. Test: one change fixes them,
or one sentence explains them.

## 6. The summary comment recipe

```
<counts> — <the one thing that decides the PR>
• <cluster name> — <tag> <file:line, file:line>
• …
```

🚫 then ⚠️ then ❕ then ❔, ↪️ side findings last, ≤12 lines. Counts read
`1 🚫 / 2 ⚠️ / 3 ❕ / 1 ❔ · 1 ↪️`; side findings are counted apart and never decide the verdict. **The verdict line is the only sentence in the summary.** A
bullet is a label plus sites; one that explains its finding explains it twice. A clause of
its own goes only to a finding with no inline home — a missing test, a merge-order dependency.
The summary is a map: anything that needs a reply gets its own inline thread. Findings kept
only in a general comment go unanswered, and when one general comment holds several, the
author answers the first.

## 7. Wording that shrinks a finding

| Instead of | Write |
|---|---|
| "Worth checking whether X — if it does, then Y" | `❔[question] **Does X?**` then `If so, Y.` |
| "`LOOKUP_LIMIT = 200` is unexplained — a line on why would help" | `❔[question] **Why 200?**` |
| "Is this intentional?" | `❔[question] **<behaviour> on purpose?**` then the consequence, then `If not, <fix>.` |
| Restating the call the author just wrote | cut — they wrote it |
| Describing an identifier in prose | name it: `` `toWireScheduleRequest` `` |

A ❔ is the question line plus at most one "If so" or "If not" line, about 30 words. A ❔ that
argues a position is a ⚠️; asked bare ("Is this intentional?"), it gets "yes" and nothing moves.

Telegraphic, still grammatical. Drop hedges and adverbs; keep the causal link (`→`, "so",
"past N") — that is what the author has to check.

## 8. Mechanics

- `antler pr comment <id> -f <path> -l <line> --blocker -m -` — stdin for anything multi-line.
- Anchor per `antler`; verify the line with `antler pr diff <id> --file <path>` first.
- **Someone else's PR** → comments. **Your own** → fix locally and push, never a comment
  (`responding-to-review`).
- Posting is an outward-facing write: name the exact comments and post them per `antler`'s write rule (the person's approval — through the queue, or failing that a yes in chat).

## 9. Round two and later

A resolved thread is the author's claim, not a fix. So:

1. **Re-check before re-approving.** Every 🚫 and ⚠️ thread resolved since your last pass, against
   the new head. Rerun the reproduction where there was one.
2. **Still wrong** → reopen the thread and reply with only what remains, at the tag it now earns.
   Where the host refuses replies on a resolved thread, open a new one starting
   `Still open from #<id>:`. Not the original text again.
3. **Your premise was wrong** → one line naming what you verified and what still stands:
   `Correcting myself on #<id>: <evidence>. <What still holds.>` Then re-check every clustered
   site that hung on that premise; it may be wrong there too.
4. **A concession or a downgrade** resolves the thread, or names who resolves it.
5. **A new finding** gets a new thread, never a reply inside an old one.
6. **A deferral you accept** closes with a ticket key and an owner, never "ignore" or "later".
7. **Intent or design still disputed after one exchange** → settle it out of band, then post one
   settling comment: the decision, who made it, the ticket for the rest, and a numbered list of
   what this PR still has to do.

## Common mistakes

| Mistake | Why it costs |
|---|---|
| 🚫 without a named trigger | Reads as opinion, gets argued instead of fixed. |
| ⚠️ without a named cost | It is a ❕; tag it so, or the author learns ⚠️ means taste. |
| ❕ on anything but style | The author is told no reply is owed, so a real cost goes unread. |
| A side finding without ↪️ | The author is asked to fix what their PR did not cause. |
| 🚫 on a trigger no caller reaches | Refuted in one line, and your next 🚫 is read with doubt. |
| A premise from a mock, a code comment or a stale spec line | The author cites the real contract and the thread ends on your mistake. |
| Reviewing a checkout instead of the PR head | The finding describes code the branch no longer has. |
| A suggested fix you did not trace | It becomes next round's blocker. |
| Contradicting another reviewer without linking their thread | The author follows one and breaks the other. |
| Approving round two on resolved threads alone | Silently resolved blockers merge unfixed. |
| A blocker phrased as a question | Gets answered, not fixed. |
| One comment per line on eight lines of one mistake | Eight threads to resolve for one fix. |
| Re-explaining inline findings in the summary | Doubles the reading for no new information. |
| A cluster needing one sentence per member | Then it is not a cluster — separate comments. |
| Reviewing N PRs in your own context | The diffs crowd out the reviews. One agent per PR. |
