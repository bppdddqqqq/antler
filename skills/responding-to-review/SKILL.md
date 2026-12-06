---
name: responding-to-review
description: Use when a reviewer has commented on a pull request you authored and the work is to address it — before the first fix, before replying, and before resolving any thread. Applies to any code host; your organisation's own skill carries the branch and commit conventions the fixes must follow. Trigger on "address the review", "what's left on my PR", "the reviewer said", "fix the review comments", "resolve the threads", or reading `antler pr comments` on a pull request you opened.
---

# Responding to review on your own PR

The deliverable is **corrected code on the same PR**, never a comment explaining the
correction. Counterpart to `reviewing-a-pull-request`, which is for reviewing other people's
work.

## 1. Read what is actually open

```sh
antler pr comments <id> --unresolved      # settled threads hidden
antler pr comments <id> --file <path>     # narrow to one file
```

`ORPHANED` means the anchored line no longer exists after a push — the comment is still
meaningful, only its line number is dead. A thread the author already answered may still
be unresolved; read the replies before re-fixing something.

Where the host refuses replies on a resolved thread (Bitbucket does), a reviewer re-raises in a
new one: `Still open from #<id>`, `Following up #<id>`, `Correcting myself on #<id>`. Read it together with the original. Read
across reviewers too: two threads that ask for opposite changes go to §7 before either is fixed.

## 2. Update the branch before doing the work

**Not after, not never.** Review findings are written against what the reviewer saw; fixing
them on a stale base verifies against code that is not what will merge, and the fix can
collide with — or be silently reverted by — what landed meanwhile.

```sh
git -C <repo> fetch origin
git -C <repo> rev-list --count HEAD..origin/<integration-branch>
git -C <repo> merge origin/<integration-branch>
```

**Merge, never rebase** — the branch is pushed, and force-push is policy-blocked. Give the
merge an explicit subject carrying the ticket key (`PROJ-424 - merge master into fix/…`);
relying on the branch name to supply the key is fragile.

If the incoming range moved code between files, run the `rebasing-moved-code` check first:
`git log <merge-base>..origin/<integration> -- <original-file>`. Git flags the deleted-from
file, lets the new file land verbatim, and silently drops what landed upstream in the moved
region. Then re-run the suite before continuing.

## 3. Fix, and check the branch name every single time

```sh
git -C <repo> rev-parse --abbrev-ref HEAD    # immediately before every commit
```

Not once per session, and not as part of a drift check — drift reports numbers without
naming the branch. Uncommitted work you did not leave there is a strong signal the checkout
moved under you.

**A push that says "Everything up-to-date" right after you committed means the commit went
to a different branch.** Check immediately. Recovery while nothing is pushed:
`git reset --soft HEAD~1`, `git checkout <right-branch>`, commit, push — then restore the
branch the user originally had out.

One commit per finding or per cluster, pushed as soon as it is green. Never batch the whole
review into one commit, and never hold a green fix waiting for the rest.

Before conceding a finding, grep for every site with the same cause and fix them together. A
fix that covers the file the reviewer anchored on but not its sibling comes back next round.

## 4. Everything is fix-forward

Force-push is blocked by a pre-receive hook and `--force-with-lease` does not help. Anything
already pushed is corrected by a **new commit on top**. Removing something from history
costs the whole branch: decline the PR, delete the remote branch, re-push, open a new PR.

## 5. Replying and resolving

Both are outward-facing writes — approval is per `antler`'s write rule. Queue a reply and its
resolve together as one `request_writes` chain (reply first), or resolve only after the reply's
`[antler-queue]` outcome has arrived (queue the reply with its write tool and `then` set, or it never wakes you): a resolve approved alone is the mistake below.

- **Reply before resolving any 🚫 or ⚠️.** A silent resolve leaves the reviewer to reopen the
  thread to say it is still broken, or, where the host refuses replies on a resolved thread, to
  start a new one. The reply is the commit and
  one line per site, numbered as the reviewer numbered them:

  ```
  Fixed in a1b2c3d:
  1. mappers.ts:308-318 reads the prior array before writing
  2. mappers.test.ts:91 covers two groups
  ```

  A bare "fixed" on a comment that named several sites hides a partial fix.
- **`antler comment resolve <id> <commentId>`** only for threads you actually addressed, and only
  after the reviewer's reproduction passes on the pushed commit. Resolving one you did not act
  on hides it from `--unresolved` for everyone.
- **Leave open** a 🚫 you refuted rather than fixed (the reviewer resolves it), and anything the
  reviewer asked a question about and still needs to see answered.
- **A ❔ gets the fact it asked for first**, then any argument. To "is this intentional", give
  the reason and who decided; a decision made during review goes into the PR description too,
  so QA does not file it as a regression.
- **A deferred 🚫 or ⚠️ names a ticket key**: agree, give the scope reason, ship a
  stopgap for the harmful case if there is one, name the follow-up. "Next PR" or "I'll add a
  TODO" without a key is an intention. No key, no resolve. A thread that is part fixed and part
  deferred resolves once the fixed sites are pushed and every deferred site has its key.
- **Settled in a call or chat** → one line in the thread: the decision, the reason, who agreed.
  "Skipped after discussion" tells the next reader nothing.

A ❕ nit owes no reply; take it or leave it. A ⚠️ important owes a fix or one reply with the
reason it waits (a TODO naming a ticket key, not an intention). A ↪️ side finding is not this PR's to fix;
acknowledge it. On a 🚫 blocker, either the code changes or you refute the trigger — "I don't think that happens" without naming why
leaves the thread open and the PR unmergeable.

## 6. When the reviewer is wrong

Check before conceding, and check before insisting. A finding written against a stale
checkout describes pre-fix code:

```sh
git -C <repo> show origin/<integration-branch>:<path>
```

If it is already fixed upstream, say so with the ref and resolve the thread. This has
produced false bug reports in both directions. If the reviewer read an older head of your
branch, reply with the commit or the current line.

**A refutation is checkable.** Give a `file:line`, a linked spec or source file, a real
payload, or your reproduction steps and what they showed. Answer a reproduction with a
reproduction. "Discussed in the team chat" or "seems all right" leaves the reviewer to
re-derive your answer, and the thread goes another round. A refutation that cites its source
usually ends the thread; one that rests on intent usually draws a reply.

Concede what the finding got right, even when its conclusion is wrong. A wrong finding often
comes from a misleading comment or test, so change that.

## 7. When reviewers disagree

Don't follow one silently; the other's ask breaks and the thread reopens. Reply on both
threads, link each to the other, and ask them to settle it. Keep it to the code, not to who
caused what.

Don't revert a correct fix to satisfy a lint rule or a second reviewer. Look for a form that
satisfies both (`a ?? b ?? false` where `||` tripped `prefer-nullish-coalescing`), and if
there is none, ask in the thread.

## Common mistakes

| Mistake | Why it costs |
|---|---|
| Posting your own findings as comments on your own PR | Carries no weight with reviewers and adds noise; the useful artifact is the corrected code. |
| Fixing first, merging the integration branch after | You verified against code that is not what merges. |
| Rebasing to tidy the branch | Pushed history cannot be rewritten here; the branch is unrecoverable by policy. |
| Resolving threads in bulk when done | Resolve only what you addressed, approved per `antler`'s write rule, and only after the reply's outcome has arrived (queued with `then` set; or in one `request_writes` chain with it). |
| One commit for the whole review | Nothing is reviewable per finding, and a green fix waits on an unrelated one. |
| Narrating the review in the commit or PR description | Descriptions get what changed, why, verification, merge order and decisions settled in review — nothing else. |
| Resolving a 🚫 or ⚠️ with no reply | An unfixed blocker comes back as a reopened or new thread, two rounds for one fix. |
| "Fixed" on a comment that named several sites | A partial fix reads as complete until the next round. |
| Deferring without a ticket key | The thread stays open, or closes on a promise nobody tracks. |
| Scope context only in a thread reply | "Not for this release" or "the rest ships in another task" belongs in the PR description, where every reviewer reads it before commenting. |
