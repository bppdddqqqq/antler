Read this when you review, comment on, open, edit, merge or chase a pull request: drafts, approval and mergeability, the diff and its cap, review threads, line anchors, reviewers.

# Pull requests

The commands are in references/commands.md; the write rules in SKILL.md,
"Write commands". What differs on GitLab and GitHub is in references/hosts.md.

## Draft pull requests

Bitbucket models a draft as an **`OPEN` PR with `draft: true`**, not as its own
state, so `antler` filters drafts client-side:

| `--state` | shows |
|---|---|
| `open` (default) | open, **drafts excluded** |
| `draft` | drafts only |
| `draft+open` | every unmerged, undeclined PR |
| `merged` / `declined` | as named |
| `closed` | merged + declined |
| `all` | everything |

Because the filter is client-side, `-n` bounds what is *fetched per repo* before
drafts are removed — so `antler pr list -n 5` can legitimately return fewer than 5 rows.
Raise `-n` if a PR you expect is missing.

To publish one — the web UI's "Ready for review" — use `antler pr edit <id> --ready`;
`--draft` puts it back; `antler pr create --draft` opens one as a draft in the first
place. Bitbucket Data Center has no publish endpoint: `draft` is a
writable field on the same `PUT /pull-requests/{id}` that `pr edit` already uses, so
this is a WRITE and carries the reviewer-echo hazard below ("Editing a pull
request after the fact"). `pr merge` refuses a draft and names this flag.

## A PR and its ticket

`antler pr <id> --issue` prints the issue key the source branch names (else the
title), and `antler issue <KEY> --pr` prints the ids of the pull requests whose branch
or title names the key, in any state. Both read names, not a server link, so a PR
whose branch and title name no key is invisible to them. `pr --issue` counts only
the organisation's own project keys (`jira.issueKeyPrefixes`), and both refuse
where the issues role is not Jira.

## Approval status, checks and mergeability

`antler pr list` prints `N/M approved` per PR (plus `, K needs-work` when anyone has
requested changes). `antler pr <id>` breaks it down per reviewer — `OK` approved,
`WORK` needs work, `-` no response — and, for open PRs, calls the merge-check
endpoint to print `mergeable=` with the blocking vetoes. Skip that extra call with
`--no-merge-check`.

`antler pr <id>` also prints a `checks:` line — what CI servers reported on the
head commit, as the code host stores it (`3 passed, 1 failed, 1 running`);
`--no-checks` skips those requests. Reach for `antler pr checks <id>` when the
question is "is it green / which check failed" and there is no `ci` role, or the
repository has no CI mapping: it lists each check with its state and link, on
any code host. Only `success` means passed — `running` and `pending` are not
verdicts. `none reported` is the host's answer; `checks: unavailable (...)`
means it could not be read, which is not the same thing.

`mergeable=` is lowercase `true` / `false`, or `unknown` when the merge check was
skipped or GitHub has not finished computing it — safe to grep, but grep for `true`,
not against `false`: `unknown` must never read as "no veto". `pr merge` refuses an
unfinished check as "try again shortly": that is a wait, not a veto.

Merge conflicts show up only there: `antler pr <id>` appends `CONFLICTED` next to
`mergeable=false` when the branch conflicts with its target. `antler pr list` never
shows this — the list endpoint has no mergeability data, so checking a whole list
means one `antler pr <id>` per PR.

"Requires approvals" in a veto is the repo's merge policy talking, not a bug.

## Reading the diff

Three levels, cheapest first:

| Command | Gives |
|---|---|
| `antler pr diff <id>` | file list with +/- counts |
| `antler pr diff <id> --full` | **every file's code**, 3 lines of context |
| `antler pr diff <id> --file <path>` | one file's code |

`--full` is what to reach for when actually reviewing a change rather than
surveying it. It is bounded: `--max-lines` (default 1500) caps total output and
says how many files it skipped, and `--width` (default 140) truncates long lines.
Raise `--context` for more surrounding code, or drop it to 0 for changes only.

For a large PR, prefer the summary first and then `--file` on what matters —
`--full` on an 18-file PR is a lot of output to carry. `--file` narrows `--json` too.

### The diff can be capped, and it says so

Bitbucket serves the whole-PR diff under a **payload budget**, not a row limit, and past
it a file is **absent from the response entirely**. No flag lifts it (`-a` returns fewer,
not more). `antler pr diff` prints `(TRUNCATED)`; `--json` sets `.truncated`. When it is
capped, `antler` completes the file list from Bitbucket's changes list: every changed
file is listed, the ones that came back without code print `(no hunks)`, and under
`--json` they carry `.hunksMissing` with `.filesListed` set at the top level. Without
`.filesListed` (that read failed) the list may still be short, and the summary names the
git command for the real one. `--file <path>` on a file the cap left out reads that file
on its own, so read a `(no hunks)` file that way. `.truncated` is a fact about the
answer, not about Bitbucket's schema, so `--json` carries it at the top level beside
`files`, and you do not need `--json-raw` to see it.

Bitbucket may flag the cut on one file's entry instead of the whole response, which sets
`.truncated` too. GitHub and GitLab are read page by page up to 3,000 files, and a list
still cut there sets it with `.totalFiles`, the server's count, and the header reads
`3000 of 3412 changed files`. Whenever it is set, `pr diff` also prints `antler: PR #<id>'s
diff came back cut short` on **stderr**, even under `--json`. A server that cuts with no flag at all
still reads as whole, so trust `git diff --name-only` over a count that disagrees with it.
Consequences:

- A count of changed files under-reports, silently, unless `.filesListed` is set; line
  counts under-report whenever `.truncated` is.
- **A small PR is not safe either** — one multi-MB fixture collapses a 17-file PR to two.
- An anchor still works on Bitbucket: when the whole-PR diff lacks the file,
  `antler pr comment --file` asks the **per-file** diff endpoint, which the budget does
  not touch — flag or no flag. Only if that also comes back empty does it refuse, and
  when the whole-PR diff was cut the refusal calls the files it lists **a partial list**,
  not the diff. On GitHub and GitLab the anchor reads the pages up to the one holding the
  file, so only a file past 3,000 is refused that way.
  Post a general comment with `path:line` in the body at that point.

## Reading review discussion

`antler pr comments <id>` prints every thread: general comments first, then inline
ones grouped by `file:line`, with replies nested under their parent and each
comment's id shown so you can reply to it. A thread headed
`path  (file comment)` hangs on the FILE and has no line: under `--json` its
`anchor` carries `line`, `lineTo` and `lineType` **only when the comment is on a
line**, so `anchor.line` is **absent**, not `0`. Read it as "no line" rather than as a
line number — replying to line 0 anchors the comment nowhere, and the server
accepts that silently. Markers: `RESOLVED` (thread settled),
`BLOCKER` (severity), `ORPHANED` (the anchored line no longer exists because the
branch was force-pushed or rebased — the comment is still meaningful, but the line
number no longer points anywhere).

`--unresolved` hides settled threads, which is usually what you want when asking
"what still needs addressing on this PR". `--file <path>` narrows to one file.
Every page is read up to `-n` (100). When `-n` stopped it with more on the
server, the line under the count says so and which threads are missing (the
oldest on Bitbucket, the newest elsewhere), and `--json` -- `{"threads": [...],
"truncated": ...}` -- carries `"truncated": true`: raise `-n` before reading
an empty `--unresolved` as "nothing left to address".

## What happened since

`antler pr activity <id> --since <cursor>` is the cheap way to ask "what changed on
this PR since I last checked". Use it instead of re-reading `pr`, `pr comments`
and `pr diff` and comparing the results yourself. Keep the `cursor:` it prints,
or `.cursor` under `--json`, and pass it back next time. `antler` stores nothing,
and the command marks nothing seen.

Each event has a `kind`. A comment event also carries a `commentAction`
(`added`, `replied`, `edited` or `resolved`), and a push carries the commits it
added. Every run reads the whole feed, so a reply to an old thread is never
missed. Only Bitbucket has a feed; GitLab and GitHub refuse by name.

**Never run `--follow` in the foreground.** It polls until the pull request is
merged or declined and does not return before then. Run it in the background,
or poll with `--since` yourself. It is not offered over MCP.

## Commenting on a line

Anchoring needs a line number **and** which side of the diff it is on. Bitbucket
accepts a wrong pairing and silently orphans the comment rather than erroring, so
`antler` validates the anchor against the real diff first and derives `fileType`
itself. The workflow:

```sh
antler pr diff 823 --file src/foo.ts     # gutter number = --line, + = ADDED, - = REMOVED
antler pr comment 823 -f src/foo.ts -l 56 -m "..."                    # ADDED is the default
antler pr comment 823 -f src/foo.ts -l 18 --line-type REMOVED -m "..."
antler pr comment 823 -f src/foo.ts -l 40 --line-to 47 -m "..."       # a range of lines
```

Anchor to an **ADDED** line to comment on new code — that is the common case and
the default. Use `REMOVED` only to comment on a deleted line, and `CONTEXT` for an
unchanged line shown in the diff. If the line is not anchorable as that type,
`antler` refuses and lists the ones that are, so a rejected attempt tells you the
right number rather than failing silently.

`--line-to` anchors the comment to a **range** rather than one line: `--line` is
the first, `--line-to` the last, plus `--line-to-type` if the range ends on a
different kind of line than it starts on. The range must be contiguous in the
diff — both endpoints in the same hunk — or `antler` refuses and says why. This is
still `pr comment`; it is not a new write command.

`--reply <commentId>` continues a thread and inherits the parent's anchor (so it
cannot be combined with `--file`). `--blocker` raises severity. `-m -` reads the
comment body from stdin, which is the practical way to post a multi-line review.

**`--blocker` is a severity, not a veto.** Whether a blocker holds a merge is the
repository's merge-check setting, not the comment's; one has been merged past. To
hold a merge, use `antler pr needs-work`. **A reply into a resolved thread is
refused** (Bitbucket answers HTTP 400): reopen it with `antler comment unresolve`
first, or post a top-level comment instead.

## Opening a pull request

`antler pr create` defaults the source to the **current git branch** and the target to
the repo's default branch, and titles the PR from the branch's last commit subject.
It refuses early, with the `git push` line to run, if the branch was never pushed.

Reviewers are the wrinkle. `antler` asks the server which default reviewers apply and
adds those, always excluding you. A Bitbucket repository may also define reviewer
*groups* (`dev-all`, one per team) which Bitbucket may only apply to PRs created
through the web UI — so if a created PR looks short on reviewers, re-create it or
add them with `--reviewer-group <group>`. The confirmation prints exactly who will
be requested, and the result prints who actually ended up on the PR. On GitLab and
GitHub `antler` adds no default reviewers and knows no groups: name people with `--reviewer`,
and expect `--reviewer-group` to be refused by name.

`--reviewer-tag fe,qa` adds everyone carrying those tags in the config's `reviewers`
section and composes with `--reviewer <login>`; `all` is an ordinary tag there, meaning
"everyone tagged" only when the config defines no `all` tag. `antler reviewers` lists the
candidates and their tags.

**A dead login fails the whole create.** Bitbucket answers a removed account with a
409 `InvalidPullRequestReviewersException` and creates nothing, so `antler` warns about
any reviewer whose login the directory will not confirm as live (`antler reviewers`
marks each candidate live / dead / unknown). The warning is not a
refusal — some accounts the PR API accepts are invisible to `/users`. Verify a name
with `antler users <fragment>`; a server may have more than one login shape
(`firstname.lastname` and `initial.lastname`, such as `c.tester`), so if one is
rejected try the other.

**Pass `-d` at create time.** A description is easy to forget, and the confirmation
line does not mention it — `-d -` reads the body from stdin, which is how to give a
PR a multi-line description.

## Editing a pull request after the fact

`antler pr edit <id>` is the repair tool for a PR opened without a description, a wrong
title, or a missing reviewer: `-t` retitles, `-d` (or `-d -` for stdin) replaces the
description, and `--reviewer`/`--reviewer-group` **add** people without dropping
anyone; `--remove-reviewer <login>` takes one off. Only an OPEN PR can be edited; a
merged or declined one is refused. Anything you do not pass is echoed back unchanged.

**The trap this command exists to contain:** on `PUT /pull-requests/{id}`, Bitbucket
treats an **omitted `reviewers` as "clear the list"** — not as "leave unchanged". A
PUT carrying only a description therefore silently strips every reviewer off the PR.
This is not hypothetical: a pull request has lost all eight of its reviewers that way.
`pr edit` always re-sends the current reviewers for exactly this reason, so never
hand-roll this PUT. GitLab is the reverse: its `reviewer_ids` replaces the set, so
`pr edit` sends it only when the reviewers change, and refuses the whole edit, naming
the login, when one cannot be resolved to a GitLab user.
The result line prints how many reviewers are still on the PR — check it, and confirm
with `antler pr <id>` rather than trusting the write's own response. For a queued edit
(`QUEUED — NOT SENT`), the outcome's `→` line is only `PR #<id> updated …`, never that
count: once it arrives, read the pull request back with `antler pr <id>` to confirm its
reviewers. That is the named exception to not reading a sent write back
(references/writes.md, step 2).

## Guards already built in

You need not pre-check these: non-OPEN PRs, drafts, self-approval, and unmergeable
PRs are all refused with an explanation before any request is sent. `pr merge` reads
the PR version itself and passes it, so a merge cannot race a concurrent update.

## Whose pull requests: `--mine`, `--reviewing`, `--reviewer`

`--mine` on `antler pr list` is answered by the code host itself — on Bitbucket from
the credential's own login, read off an API response header, on GitLab from its
`/user` endpoint, on GitHub from its `/user` endpoint through a repository-scoped
search. `--reviewing` (PRs I am a reviewer on) and `--reviewer <login>` work the
same way on all three, and combine with `--mine`. On GitHub a reviewer filter means
a review still *requested* -- GitHub takes a reviewer off the request once they
submit one -- so a PR already reviewed drops out. A filtered GitHub listing costs
one search plus one read per row, so keep `-n` modest. None of them needs a username
to be hardcoded, and none is related to any username the *application* under
development displays.
