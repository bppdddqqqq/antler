# `antler tui`: the terminal browser

A keyboard-driven browser over the same sources `antler` talks to. It reads
every role the organisation fills -- issues (Jira, GitLab or GitHub), code
(Bitbucket, GitLab or GitHub), the wiki (Confluence or GitLab) and CI
(Jenkins or GitHub Actions) -- and it can **write to pull requests** on the
code host -- comment (general, threaded reply, or on a specific diff line),
approve / needs-work / withdraw, edit the title and description, merge,
publish a draft, decline, and open a pull request from a pushed branch. It
makes two **issue** writes on whichever tracker the issue is on: creating an
issue, and assigning one to yourself. Every one of those is a real network
call, gated behind a confirmation that says what it will do, in words, before
anything is sent -- with `antler`'s own `--dry-run` request one key (`r`)
away. `antler tui --read-only` turns writing off entirely: it refuses even to
open the confirmation, before any preview runs.

No write is built inside the browser. Every one goes through the same code
and the same confirmation gate its `antler` command uses -- the same guards
(an omitted `reviewers` is never silently cleared, a merge always reads the
pull request's current version, an inline comment is checked against the real
diff) -- and the request shown under `r` is the gate's own `--dry-run` output,
not a paraphrase of it.

See the [README](../README.md) for installing antler, and
[docs/antler.md](antler.md) for the commands this sits on top of. To try the
browser without a server, see [`--fixtures`](#--fixtures).

## Starting it

```sh
antler tui                                     # reaches the same servers antler does
antler tui --fixtures DIR                      # one directory of recorded responses, no network -- see below
antler tui --read-only                         # browse only: writing is refused outright
antler tui --no-quote-context                  # don't quote the parent comment into $EDITOR
antler tui --mouse                             # let the mouse wheel scroll the pane under it, this run
antler tui --issue PROJ-355                    # start on one issue
antler tui --pr 823 [--repo acme-web]          # start on one pull request
```

It is laid out for a terminal of at least 60 columns by 16 lines. Smaller
than that it still draws, cramped rather than refused: the frame stays
exactly the terminal's size and no row runs past its right margin, so a
window you shrank on purpose keeps working.

It opens on the **dashboard**: one tab per section, each with a count, and the
active section's rows in the list pane. The first tab is the **Overview**,
which says on one screen what needs you now (see "The overview" below). The
board follows where you start it: a project you are working in can carry its
own, and your own config file can override that one project's or give a board
for everywhere else (see "Which board, and whose rows" below). With none
written down anywhere you get the Overview and then the tabs `antler tui`
derives from the project (see "The dashboard" below); one your organisation
cannot answer is named on the tab row. See
[docs/configuration.md](configuration.md#the-antler-tui-dashboard) for writing
your own. The first tab is fetched the moment the program starts; each other tab is
fetched when you first switch to it, and reads `…` until then.

`--issue KEY` and `--pr ID` start on that one issue or pull request instead,
and it is exactly the screen you would reach by walking there: it sits on
the dashboard (or the menu), so Esc goes back to it and every key works as it
would have. `--repo` says which repository the pull request is in, as it does
for `antler pr` -- a bare slug joins the configured project, `PROJ/slug` is taken
whole -- and with no `--repo` it is the first configured one. It qualifies
`--pr` and nothing else: the dashboard and the menus underneath are the ones
you get without it. The two are made to be launched from outside, such as a
link in a status line, where a browser tab would otherwise open.

With no tabs at all — `tui.hide` naming every tab, the Overview and what
it derives included — it opens on the system menu instead.

**It starts for any organisation that fills one of its roles** — `issues`,
`code`, `wiki` or `ci` — and shows what that organisation fills. A role it
does not fill has no menu row, no derived tab and no Overview widget, and its
menu key says so in the help's words for that key -- `the code host: this
organisation fills no such role (see: antler context)`, or `the wiki: …`; a
section you wrote for such a role is refused by its title. The menu keys keep
their numbers whatever your organisation fills: `3` is the wiki whether or
not you have one. A code host whose
configuration names no repository has no pull requests to list, so the code
menu's first row is `No repository configured`: its pane shows the exact
command that adds one, `Enter` puts that command on the status line, and `y`
copies it from there. `My PRs` on the Overview says the same, a code section
you wrote that names no repository of its own fails its tab with the same
command, and `Needs you` is not drawn, since `antler log`'s scan reads every
configured repository.
The command is

```sh
antler config set github.repos '["owner/repo"]'
```

with the code host's own kind and spelling (`gitlab.repos '["group/project"]'`,
`bitbucket.repos '["repo-slug"]'`), or
`projects.<project>.settings.<kind>.repos` when a project resolved here,
this organisation is its primary, and the project's name is one plain word
(see
[Where a project key belongs](configuration.md#where-a-project-key-belongs)).
Start `antler tui` again afterwards. An organisation that fills none of the
four roles is refused, naming the profile to give it one in.

**A role filled by a source that cannot be opened does not stop it either.**
When code is on a Bitbucket Cloud source, which no adapter serves, or a
source's credential is missing, the rest opens: that role keeps its row on
the system menu, and its menu is one
line saying why, in the words `antler` itself uses for that source --
`cannot open: source "the-code" is kind "bitbucket" under contract
"bitbucket-cloud", which cannot fill the code role in this build` -- with
`antler context` named as where to look. `!` and `y` have the whole of it.
A section reading that role, yours or derived, is left off the board with
the same reason under `?`, and `--pr` or `--issue` asking for it is refused
with it, and the Overview names it in a line of its own. Only an
organisation none of whose roles opens is still refused.

## Agents: use `antler`, not the browser

**An agent must never launch `antler tui`.** It is a full-screen program
that blocks on keyboard input from a real terminal — an agent session has no
one there to press a key, so the call would simply hang until it times out or
the session is killed. And because it can write to pull requests, the process
left hanging is one that could comment, approve, or merge if a keystroke ever
landed. Every read it can show you, and every write it can make, is also
available non-interactively through `antler` (see `skills/antler/SKILL.md`
for Claude Code, `AGENTS.md` for every other harness). This file documents
the browser for a human at a keyboard only.

`antler tui` refuses to start when stdin is not a terminal (`antler tui needs
a terminal`), which turns the hang into an error. That is a backstop and not
permission: it cannot fire when a harness does hand you a terminal.

## View tree

```
dashboard (h / l switch tabs from any depth; Enter opens the row's own screen below)
│   the landing screen, the Overview first -- see "The overview" and "The dashboard" below. With no sections the
│   system menu is the root instead, and 0 is simply that.
│
0 system menu (0 / 1 / 2 / 3 open the menu or a system's menu on top of the
│              screen you are on, so one Esc comes back to it; with no tabs they
│              reset to the landing menu instead)
├── 1 Issues                         whichever tracker fills the issues role: Jira, GitLab or GitHub
│   ├── My issues                    assigned to you, not done; a assigns to you
│   │   └── <issue>                  a assigns to you
│   │       ├── Description          related issues and the description
│   │       ├── Comments             every comment at once -> one row per comment,
│   │       │                        that comment alone in the right pane
│   │       └── History              what changed, oldest first, as antler issue history
│   │                                prints it (where the tracker keeps one)
│   ├── Project issues               the configured project -- or every registered one -- every status
│   ├── Current sprint               the same, narrowed to the open sprint (Jira only; absent elsewhere)
│   ├── Boards                       every Jira board of the project (Jira Data Center only; see "Jira boards");
│   │   └── <board>                  Enter opens one as a screen of its own: Columns or List, as a board tab
│   ├── JQL/GLQL/GitHub search       prompts for a query in the tracker's own language, sent as typed
│   └── Open issue...                prompts for a key (PROJ-123, group/repo#42, #42), then opens it
├── 2 <code host>                  titled with the host's own name: GitHub, GitLab or Bitbucket
│   ├── No repository configured     only when the code host names none: the command
│   │                                that adds one; Enter puts it on the status line
│   ├── Repos in the project         every repo antler can see; with no project (owner,
│   │                                group) configured, the command that names one,
│   │                                and nothing is asked of the host
│   │   └── <repo>                   -> that repo's PR list (opens on all-open; s cycles)
│   ├── PRs <repo>                   one row per repository the code host's <kind>.repos names
│   │   └── <PR>                     v X u c e m W x write here too (see "Writing" below)
│   │       ├── Overview             description, reviewers, approval state, CI checks,
│   │       │                        whether it can merge (read when opened)
│   │       ├── Diff                 one row per changed file -> per-file hunks;
│   │       │                        Tab into the right pane, pick a line, c comments on it
│   │       ├── Comments             one row per thread -> that thread, nested;
│   │       │                        Tab into the right pane to pick a comment to reply to
│   │       └── Activity             every event, oldest first, as antler pr activity
│   │                                prints it (where the host keeps a feed)
│   └── Branches <repo>              one row per repository the code host's <kind>.repos names;
│                                    each branch annotated with its PR (see "Badges");
│                                    C creates a PR from the selected branch
└── 3 the wiki, named by its source: Confluence, or GitLab wiki
    ├── Spaces                       -> CQL search scoped to that space, most recently changed
    │                                   first; on a GitLab wiki, which cannot be searched, every
    │                                   page in the project, in the wiki repository's path order
    └── Search                       prompts for free text or raw CQL; only where the wiki
        │                            can be searched, so not on a GitLab wiki
        └── <page>                   rendered body.storage HTML as text
```

On a Jira Data Center project the project's issue list is not always a tab of
its own: its slot holds up to three board tabs instead (see "Jira boards"),
and a board's card opens the same issue screen as any row above.

Each file row in `Diff` shows how many lines it added and removed.

On a Bitbucket diff capped by its payload budget, a file the diff sent no hunks
for still gets a row (the list is completed from the pull request's changes
list), with `capped` in place of its counts. Its pane says
`(no hunks: past the diff cap)` and names the `antler pr diff <id> --file <path>`
command that reads it on its own.

### The overview

The first tab is the **Overview**: four framed widgets that say, across every
organisation the project binds, what needs you now.

| Widget | Lists | Read from |
|---|---|---|
| `Needs you` | reviews requested from you (`review`), replies or new comments on your own pull requests, including ones that arrived after your latest push (`reply`), and issues newly assigned to you (`new`), each with its age | `antler log`'s scan, classified against your seen marks |
| `My PRs` | your open pull requests, with their approvals (`1/2 ✓`) and, only when the organisation fills the `ci` role, the CI state of the head (`passed`, `failed`, `running`) | `antler status`'s pull-request read, plus one build-list read per mapped project |
| `My issues` | your open issues, under a heading per status in workflow order, each counted | `antler status`'s issue read |
| `CI` | failing or running builds on your pull requests, then each mapped repository's main branch | the `ci` role's build lists |

A pull request in `Needs you` and in `CI` is named in its host's own word --
`MR #6` on GitLab, `PR #9` on GitHub and Bitbucket -- as the notifications
section names one; `antler log` itself still prints `PR #6` on every host.

A widget whose role no organisation fills is not drawn, and the grid closes up.
A role an organisation fills and that could not be opened is said in one line
under the header -- `cannot open: the code host, issues @public` -- so a code
host that would not open does not read as a day with no pull requests; `!`
opens every reason. A code host naming no repository reads nothing here: `My
PRs` says `no repository configured: <the command that adds one>` in place of its rows
and counts nothing, and `Needs you` and `CI` are not drawn for it.

The count in a widget's title edge is coloured by state: `Needs you` is red
whenever it is not zero, `My PRs` and `CI` are red when a row failed or needs
work and yellow when one is running, and a zero is dim. Only the items count
toward the colour: a read that failed says so in its own red row, and a widget
still loading, or holding nothing but failed reads, shows no count at all. The
tab's own count is the `Needs you` count, and with no organisation reading
`Needs you` the tab has none. The header line under the tab bar is the
project, the time, and how long ago the oldest of the Overview's reads landed;
it is redrawn once a minute from the cache, so the time and the ages move
without a key being pressed.

**Layout.** From 110 columns the widgets sit 2x2; below that they stack, one
to a row. Every frame is exactly the terminal's size, and a widget too short
for its rows shows as many as fit and ends `+N more`; at 60x16 each keeps its
title edge, with its count. The focused widget's frame is accented and the
others are faint.

**Keys.** `Tab` and `Shift-Tab` move between widgets, `j`/`k` move inside the
focused one. The cursor starts on the widget's title. `Enter` on a title (or on
a status heading or a note) opens the widget full screen as an ordinary list;
`Enter` on a row opens that item's own screen, and a build from `CI` opens the
build's screen. `Esc` comes back with the same widget focused on the same row,
and so does `h`/`l` away and back. `?` shows the help with the board's notes.
The mouse wheel does nothing here.

**Nothing here writes or marks anything seen.** Every write, yank, open-in-
browser and search key answers `the overview is for looking -- Enter a row to
act on it`: a widget row is a glimpse, so act on the list `Enter` opens. The
one exception is `y` while an error is on show -- a panel's, or a write that
failed after you closed its confirmation -- which copies the whole error, as
it does on every other screen.
`Needs you` is `antler log`'s scan and, like the notifications section below,
advances no mark.

**What it says when it cannot say more.** Where a code host keeps no activity
feed, `Needs you` shows only reviews and assignments and ends with
`no activity feed here: replies are not shown`. With no seen marks yet
(`antler log` has never run in a terminal) every issue counts as new, and it
says `no seen marks yet: every issue counts as new`. A widget whose read fails
says so inside itself (`@<organisation>: could not be read: ...`) and never
raises the banner, so one organisation's refused credential does not cover
another's rows; the other widgets are unaffected. Rows of another bound
organisation follow the acting one's, ordered by name, and end `@<organisation>`.

At start the Overview's reads are the only reads. `r`, `R` and the refetch
timer refresh it like any shown tab, and running builds follow the timer; a
timer tick keeps the last answer on show until the new one lands, so the
cursor stays where it was. Each load costs one `antler log` scan per
organisation, its watched entities included, plus one activity read for each
of your own pull requests that moved past its seen mark, until you mark it
seen.

### Jira boards

On a Jira Data Center project, the slot the project's issue list would have
holds **up to three of the project's boards**, each its own tab titled by the
board's name. They are the boards that hold an open issue of yours (not in the
Done category), the one with the most recently updated such issue first;
ties go to the lower board id. It is the ranking `antler board list --mine`
prints, so the command shows why a board is or is not a tab. The rest are one
pick away: the `1` Issues menu has a **Boards** row listing every board the
project has (id, type, name), and Enter opens one as a screen of its own, the
same as a tab.

The slot is read **before the terminal opens**, under one five-second deadline
shared by every organisation the project binds (and covering the opening of
those organisations), and it checks at most ten boards. A server that is slow,
refuses, or cannot be reached costs only the slot: the tab is the plain project
issue list, and `?` says why (`antler could not read <PROJ>'s boards:
<reason>; showing its issue list instead`). A deadline that passes
mid-ranking costs the slot whole, the same way (`no answer within 5s`): the
boards it never reached might have outranked the ones it did. A board whose
read fails mid-ranking costs that board and the ones after it: any boards
already ranked are kept as the tabs, and `?` names the failure. A project with no board holding an issue of yours also keeps the
issue list, and `?` says the Boards row lists them. A tracker with no boards
(Jira Cloud, GitLab, GitHub) never has this: its issue tab is the list.

`tui.hide` names a board tab by its name, like any tab. A hide that names a
board when the slot failed, and so made no board tabs, is the usual line under
`?` (`tui.hide names "<title>", which is no tab on this board`) beside the
slot's own note: two lines, one for the read that failed and one for the hide
that found nothing.

**Two views.** A board is drawn as its **Columns**, one framed pane per
column, in the board's order, each titled with its card count; or as a **List**,
one list with a heading per column. `b` switches, and the choice is remembered
per board (across `h`/`l`, a pop and a refresh). Without a choice a board opens
as Columns when every column fits and as the List when they do not: a column
needs about 19 cells of text, so at 160 columns up to seven columns fit, at
100 up to four, and at 60 up to three. A board whose Columns you chose, on a
terminal too narrow for them, is drawn as the List with the status
`columns need <n> cells -- showing the list`; the choice stays and returns
when the terminal widens. Both views show one **header row** under the tab bar:
the board's name, the sprint shown and when it ends (`07-14`), `(+N more
active)` when several run, the quick filter and the person it is narrowed to,
`+N not on a column` for cards in a status no column holds (counted, never
drawn in a column that does not hold them), and `PRs could not be read`.

**What a board shows.** A scrum board shows its active sprint (the one
running now, else the one ending first), and with no sprint active says so and
draws no cards: the backlog is not shown. So a scrum board can earn its tab
from an open issue of yours in its backlog and then show a sprint holding
none of your cards. A kanban board shows what its own
sub-query selects, less issues that have been done for more than two weeks. At
most 200 cards are read. A card shows its key, summary, assignee and story
points (its status is its column), and the **linked pull request** where one
names the card's key: an open one before any other, and among equals the
newest -- the higher id within one repository, the later `Updated` across
repositories, whose ids count separately -- as `#823 1/2 ✓ passed` (`+n`
when others name it too). The CI word is drawn **from the cache only**.
The board's own read never fetches CI; the word appears once something has read
it (the Overview's `My PRs`, or the pull request's detail), and the one place a
board reads it is the detail of the card the cursor is on, or a card's issue
screen. A failed CI read costs the word, never the board. A failed pull
request listing costs the links (`PRs could not be read`), never the cards.

**List.** The cursor moves over headings and cards. Enter on a heading folds
or unfolds the column (its count stays whole), Enter on a card opens its issue
screen, and the detail pane shows the card with its pull request above.

**Columns.** There is no detail pane (`p` says so): Enter opens the card's
issue screen, with the pull request and its CI above the description, and Esc
returns to the same card. `←`/`→` and `Shift-Tab`/`Tab` move to the previous or
next column, keeping the row where the column has it; `j`/`k`, `g`/`G` and
`Ctrl-D`/`Ctrl-U` move in the column. A column too short for its cards ends
`+N more` and scrolls with the cursor. The cursor is remembered **by card**, so
a refresh, a resize across the fit threshold and a switch of view keep the
same card selected.

**`f` and `F`.** `f` picks an assignee from the cards on screen and narrows
the board to their cards, with no request; Esc returns to the whole board.
`F` picks one of the board's **quick filters** and reads the board under it.
Jira Data Center serves none (measured), so it is handed no quick-filter
read at all, and `F` says `F: this organisation's boards have no quick filters
here` and opens nothing; the key is there for a server that has them. A
server that answers that it serves none (`tracker.ErrNoQuickFilters`) takes
the picker away with `F: this server has no quick filters`, and `F` is not
offered on that organisation's boards again; a board whose list is merely
empty shows the picker with its one row, `(none)`.

**Nothing on a board view writes.** Every write key answers `the board is for
looking -- Enter a card to act on it`, as the Overview does; a card's own
screen has the issue writes every issue screen has, and `--read-only` still
turns those into hints. A write made anywhere else drops the cached boards, so
the next look reads them again. The board refetches on `r`, `R` and the timer
like any shown tab; a timer tick keeps the board on show until the new answer
lands, as on the Overview, so a Columns view never blanks to `loading` and the
cursor stays on its card. Each load costs one read of the board's configuration,
one of its sprint, one of its cards, and one pull request listing per
remembered repository.

### The dashboard

```
 [PROJ (2)]  repo-one …   CI (!)    not shown: Runbooks (? says why)
 PROJ
> #823   open     review Fix the thing
```

Each tab is a section's title and a count, and the three counts mean three
different things: `(2)` is what the section's fetch returned, `(0)` is a fetch
that returned nothing, `…` is one that has not landed yet, and `(!)` is one
that failed.

**A count is never a cap drawn as the total.** Every list is read with a cap
(fifty issues or pull requests unless the section sets `limit`, a hundred
repositories, two hundred board cards), and a list the cap cut says so: `(50 of
312)` where the server counted what matched -- Jira, a board -- and `(50+)`
where it said only that more exist, or came back full and said nothing. The
list pane's title and the status row (`50 of 312 rows`) say the same.

**Only the first tab (the Overview) is fetched when `antler tui` starts.** Every other tab
reads `…` until you first switch to it, which is what fetches it; a count is
a thing somebody looked at, and a project can have many tabs. A tab you have
been to keeps its rows until `r` or the timer asks again.

**Which tabs there are, in what order.** With nothing written down the board is
built from the project you started in (the rules are in
[docs/configuration.md](configuration.md#tabs-the-board-derives)):

1. The `Overview`, always first.
2. The project's issue list, titled by its Jira project key.
3. One tab of open pull requests per remembered repository, titled by its slug.
4. `CI`, when the organisation fills the `ci` role and a repository is mapped
   to a job.
5. Each other organisation the project binds, the same way, labelled
   `@<organisation>`.
6. Your own `tui.sections`, after the derived tabs. `"sections": []` is the
   Overview and the derived tabs alone.

A tab named in `tui.hide` is not there at all, the Overview included: hide
`"Overview"` and the first remaining tab lands. A derived tab the organisation
cannot answer is left off, and the tab row names it, `?` says why.

**The `CI` tab is read-only.** Its rows are recent builds, newest first, across
the repositories mapped to a job, and the pane beside them is the build as
`antler ci build` prints it. The id comes first, then the status, the start
(said as every pane says a time; see "Descriptions and comments"), the commit
and the job. `Enter` opens the build's own
screen (the same one the Overview's `CI` widget opens) and no write key acts
on it. A running build is the one thing that changes by
itself: with `tui.refetchMinutes` set, every tick refetches the tab's list and
forgets the detail of every running build, then asks again for the one under
the cursor only -- another running build's detail is asked for when you next
select it. A finished build's detail is kept, since it cannot change. With the timer **off** nothing would, so a running row
says how old the list is instead of claiming a present -- `running · 4m ago` --
and the age is redrawn once a minute from the cache, without a request, while
such a row is on show. The tab on show is a filled pill in colour and wrapped in
brackets (`[PROJ (2)]`) without it, so it reads under `NO_COLOR` too. A tab bar
too wide for the terminal shows whole tabs only, never one cut mid-word: `‹`
says some are hidden to the left and `›` that some are hidden to the right,
and switching scrolls the bar so the tab you switched to stays in view. The bar is drawn at every depth, not only on the
dashboard, because every screen you are on belongs to one of its tabs.

**Every tab keeps its own history**, as a browser tab does. Drill into a pull
request's comments on one tab, press `l`, and the next tab opens on its own
dashboard; press `h` and you are back on those comments, on the same row, in
the same pane. `h` and `l` work from any depth and wrap at either end. A tab
you have not visited yet opens on its dashboard. Switching tabs fetches
nothing that is already cached, and cancels the detail the cursor was resting
on, which belonged to the tab you left.

`0` and `1`/`2`/`3` open the menus **on top of the tab you are on**, not in
place of it, so `Esc` returns to the screen you opened the menu from with its
row and pane. Pressing a menu key while a menu is on top replaces that menu
instead of stacking another (`1`, `0`, `2` is looking for the right menu, not
building a history of them), so one `Esc` is always enough. With no sections
there are no tabs: the landing menu is the bottom screen, and these keys reset
to it.

The status row names where you are: see "The status row" below.

A section that fails costs its own tab and nothing else: its error is in its
own list, not on the banner over whichever section you are reading. `r`
refetches the section on show, `R` every tab you have been to; a tab you have
not shown yet has nothing to refetch and is asked for when you first reach it.

**Details stay fresh two ways.** A landing list that says a row changed since
its detail was stored drops that detail (an issue's description and comments, a
pull request's comments), and the next time the row is selected it is fetched
again; a row that did not change keeps what it has, so an unchanged list costs
no extra requests. A pull request's overview and comments are also fetched
again when you select its row (on a PR list, a dashboard code or notifications
section, or a pull request's Overview row) once they are older than the
refresh interval (`tui.refetchMinutes`, else five minutes; never under one
minute), while the detail pane is shown. The reason for that second rule, on
every code host rather than only those that need it, is in
[docs/architecture/tui.md](architecture/tui.md#how-a-detail-stays-fresh).
Issue details are not age-expired, and a failed read never ages out (a 429's
own two retries aside, see "Caching"). A pull request's detail kept from a
refresh that failed is asked for again once the failure is as old as the
same interval, when its row is selected -- once per interval, not on every reload -- unless a 429
refused it, which waits for your `r`. Neither rule touches what an open screen is listing: a Comments screen,
on this tab or another, keeps its comments and your place in them until you
refresh it with `r` or `R`. Any detail older than a minute says so in its
frame's title, `· fetched 2h ago`, and `r` refreshes it along with the list.

A dashboard left open does **not** refetch on its own unless you ask it to:
set `tui.refetchMinutes` in your config file (see
[docs/configuration.md](configuration.md#the-antler-tui-dashboard)) and every
tab you have been to is fetched again on that interval, whatever screen is on
show. A tab you have not shown yet is left alone. The
section you are looking at reads `refreshing` and `loading` until its answer
lands, and the cursor goes back to the row it was on (the Overview and a
board tab keep their last answer on show instead); a screen you drilled into
is not interrupted, and the dashboard behind it is up to date when you come
back. A section whose last fetch is still out when the next tick comes is not
asked for twice, and a tick while a write is being confirmed is skipped. A
timed refetch does not give a throttled section its two automatic retries back
(see "Caching" below) — only a fetch that succeeds, or your own `r` or `R`,
does that.

A derived tab your organisation cannot answer is **not
shown**, and the tab row says so by title; `?` on the dashboard puts the sentence explaining each
one above the key list. A CI source that cannot be opened, or cannot list a
project's builds in one request, is one of these: the `CI` tab is not shown,
and `?` says why under "Not on this dashboard". `?` also lists **board notes**, lines about no tab at
all: an organisation that derives no issue-list tab for want of a project,
another bound organisation that could not be opened, and a `tui.hide` entry
that names no tab. When there are tabs, the tab row counts them, `+2 notes (?)`,
if it has room.

`Enter` on a row opens the same screen the menus reach — a pull request's own
menu, an issue, a page — and `Esc` comes back to the tab you left. A section's
rows are fetched the way the equivalent `antler` command fetches them: a code
section is `antler pr list` with the section's state and filters, over each of its
repositories; an issues section is `antler mine`, `antler issues` or `antler issue query`, in
whichever form your tracker reads; a wiki section is the spaces list's own
query for its space, or `antler cql`'s rule for its `cql`.

A **notifications** section is `antler log` on a tab:

```
 [Inbox (4)]  PROJ (2)
 Inbox                                   #823
  NEW  PROJ-100 The first ticket        UPD · repo-one · 0/1 approved · 1d ago
> UPD  PR #823  Fix the thing
  WAIT PR #812  Tidy the other thing    #823  Fix the thing
  YOU  PROJ-101 The second ticket
```

The rows are that command's report in its order — what changed since you last
looked (`NEW`, `UPD`), then what waits on others (`WAIT`), then what waits on
you (`YOU`) — and the detail pane heads the row's usual overview with the line
`antler log` prints under it. `Enter`, `o`, `y` and the write keys treat a row
exactly as they treat the same pull request or issue on any other list.
**Nothing here marks a row seen**, opening it included: the tab's content is
the marks, so a tab that marked what it showed would empty `antler log` the first
time you looked. A row leaves when `antler log --seen`, or `antler pr` / `antler issue`
in a terminal, marks it; `r` refetches the tab to see that. It is not on
the default board, because one load costs what one `antler log` run does —
see [docs/configuration.md](configuration.md#a-notifications-section) for that
and for where it is refused.

`Comments` and `Diff` are the two screens with a **selectable right pane**:
`Tab` moves focus into it, and the cursor there moves node-to-node (one
comment, one diff line) rather than line-by-line. See "Writing" below.

#### Which board, and whose rows

`antler tui` takes its board from the project that resolves where it is
started. **Where the sections come from, first match wins:**

1. The person's `config.json` `projects.<name>.tui.sections`: a personal override for one project.
2. The resolved project config's `tui.sections`.
3. The person's global `tui.sections`.
4. Nothing: the Overview and the derived tabs.

`refetchMinutes` and `hide` are chosen from the same four layers, **each on its
own**: a project that states only a refetch interval still gets your own
sections, and one that states only sections still gets your own timer. The
derived tabs come from the project, not from a layer, and `hide` is applied to
them last. Theme and mouse are
always your own global ones. How to write each layer is in
[docs/configuration.md](configuration.md#where-the-board-comes-from).

The board is chosen once, when the program starts. To see another project's,
quit and start `antler tui` again from inside that project, or with `--for`.

**A section can read another organisation the project binds**, by naming it
in `from`. Its tab says so:

```
 [Mainline (2)]  Public reports @antler-public (1)
```

On a **notifications** section, a row read from another bound organisation
shows its ref in the label column (`antler-public-github:#42`), the way
`antler log` titles such a row.

**A row read from another organisation is that organisation's.** `Enter`, `o`
and every write key on it go to that organisation's own server, never to the
acting one's: the same `PROJ/repo-one#823` on two organisations is two pull
requests. A write's confirmation modal says so before you press `y`, with the
line the command line prints for a write that reaches an organisation other
than the project's primary:

```
  target: organisation antler-public (source antler-public-github at <host>), not project example-project's primary example-org
```

A write that reaches the primary prints no such line, so a board reading one
organisation looks exactly as it did.

**A command handed over for such a row names the organisation too.** The
`no write here:` and `read-only:` hints, and `y` copying the command out of
either, end in `--for <organisation>` on another organisation's row, so the
command you paste reaches the entity the row shows rather than the acting
organisation's entity with the same id. In a run `--for` narrowed to an
organisation other than the project's primary, the rows that organisation
answers -- a section with no `from`, and the notifications rows read from
it -- are its rows, so their commands end in `--for` it as well (a row read
from yet another organisation keeps its own `--for`):
a shell in the same clone acts as the primary. Only in a run nothing
narrowed does a command for the acting organisation's row carry no `--for`.

**`I` takes the tab's organisation, and `C` follows its row.** Creating an
issue is not about the row under the cursor: on a `from` tab it creates in
that tab's organisation (its preview shows the `target:` line above
when that is not the primary), and on a
notifications tab it creates in the acting organisation, whichever row the
cursor rests on. `C` creates a pull request from the row's own repository and
branch, so it goes wherever that row's organisation is.

**What stays the acting organisation's:** the menus (`0`–`3`), and what
`--issue` and `--pr` open. To browse another bound organisation's menus, start
`antler tui` with `--for <organisation>`.

Under `--for` naming an organisation the project binds, the board does not
change: same project, same sections. Sections with no `from` then read that
organisation, as any unqualified command does under `--for`, and a section
naming `from` the primary reads the primary.

## The status row

The screen ends with one row, the **status row**: where you are, what just
happened, and the keys that do something here.

```
  PROJ @acme › #823 Fix the thing › Comments   2 rows, 3m ago   q quit  j/k move  Esc back  Tab pane  h/l tab  r refresh  c reply  ? help
```

- **The breadcrumb** names the tab (with `@organisation` when the tab reads
  another organisation) and every screen you drilled into, joined by ` › `.
- **The status** is transient: a row count and the list's age, an error, the
  last write's outcome, what `y` copied. A bold auth/network banner above the
  panes replaces the notice until things recover.
- **The keys** are this screen's own, and **`? help` is always the last of
  them**. While an error is on show -- the banner, a failed write, a panel's --
  or rows or a detail are kept from before a refresh that failed, they lead
  with `! error`, since a row cannot hold most errors and `!` opens the whole
  of one. A status that says it in words (`— press ! to see it`, `— ! for
  why`) has no `! error` beside it, unless the row cuts those words. Where
  Enter opens nothing (a build's own screen, the help) `Enter open` is not
  offered, and where Esc goes nowhere (a tab's own
  screen, the landing menu) `Esc back` is not. The Overview offers `Tab
  widget`; a board in its Columns view `←/→ column  j/k card  b list  f
  person  F filter` (no `F` where the server has no quick filters, as Jira
  Data Center has none); its List view `b columns`. A screen also names its
  main writes, the keys nobody guesses: `v approve  c comment` on a pull request list,
  `v approve  c comment  m merge  x decline` on one pull request (`x close`
  on GitHub and GitLab, the host's own word), `c comment` on a diff, `c reply`
  on a comment thread, `C new PR` on the branches, `a assign me` on an issue
  list or an issue. A key the code host cannot carry out is not offered, and
  under `--read-only` no write key is. The rest of the writes are under `?`.
- **Inside a confirmation, or a prompt, the keys are its own**, never the
  list's, which it does not hear: `y send · Esc cancel · r request` (`Enter
  send` for a typed `yes`), `Esc close` while a write is sending, `any key
  close` when it is done, `e reopen in editor · y copy · ! error · any other
  key close` when it failed; `Enter ok  Esc cancel` at a prompt.

**A key is shown whole or not at all.** When the row does not fit, what goes
first is the breadcrumb, from its left, down to its last screen (`… ›
Comments`), which says what is on show; then the keys, one at a time, least
useful first (`j/k move`, `r refresh`, `h/l tab`, `Tab pane`, `q quit`, `Esc
back`, `Enter open`, the screen's write); then `! error`; then the rest of
the breadcrumb; then the status, cut with `…`. `? help` goes last of all,
and `! error` stays beside it while the status is what is cut: a late
failure's reason too long for the row is still one key away. At 80
columns a pull request list reads `… › PROJ/repo-one  (all-open)   2 rows,
just now   v approve  ? help`.

The layout is designed for 60×16; below that it degrades rather than refusing,
as [Starting it](#starting-it) says.

## Badges

A PR list row and a Branches row both carry a **badge** — the one thing worth
saying about that pull request, coloured by how much it wants from you:

| Badge | Style | Means |
|---|---|---|
| `review` | magenta, bold | you are a reviewer and have not reviewed it yet |
| `needs work` | yellow, bold | somebody asked for changes |
| `draft` | dim | not ready for review |
| `2/2` | green | every reviewer has approved |
| `1/2` | plain | partly approved |
| *(nothing)* | | no reviewers |

One badge per row, in that order of precedence: a review *you* owe outranks
one somebody else owes, which outranks the PR not being ready for one at all.
Two annotations competing in one column is how a row stops being readable at a
glance — and on the PR list the `[DRAFT]` column still shows draft-ness
independently, so nothing is actually lost to the ordering.

The badge column is sized to the widest badge in the list, so a list with
nothing urgent in it does not spend ten columns saying so.

**`review` needs to know who you are.** That comes from one extra call to the
code host per session, asking who your credential is, fetched in the
background: the list renders first and the badge appears on the next redraw.
Matching is on the reviewer's login, never on a display name, since two
colleagues can share one. If the lookup fails — the host unreachable, a token
refused — every other badge still renders and `review` simply does not appear
until a later list asks again and gets an answer. A missing badge is safe; a
badge on the wrong pull request is not.

On **Branches**, the annotation is the PR's number and badge (`bugfix/PROJ-355
#823 review`). It comes from the PR list's own fetch, under the PR list's own
cache key, so visiting Branches warms the PR list and vice versa. The branch
list renders on the branch fetch alone and never waits for the join — if the
PR fetch fails, the branches are still listed, without annotations.

Under `NO_COLOR` the badge words stay and the colour becomes emphasis:
`review` and `needs work` bold, `draft` dim, the rest plain. On `TERM=dumb`,
which is the terminal saying it can draw no attribute at all, the words are
all there is. The colours and the emphasis are yours to change — see
[Theme](#theme).

## Issue lists

`Project issues` and `Current sprint` are the same screen with a different
filter; so is the list you get by picking a developer. All three take their
project from config — and with none configured, cover every project the
organisation registers, exactly as `antler issues` does — and none of them filter
by status: these lists are about what the project has been doing, so Done
issues appear. The search row, named after the tracker's language, is there
for anything narrower.

### `s` sorts, server-side

`s` cycles the ordering: `updated` (newest first, the default), `priority`
(High first), then `key`, `summary`, `assignee` and `status` A–Z. Each
direction is the one anybody wants, so there is no separate reverse key.
`key` sorts by issue number, numerically.

The sort is asked of the server -- on Jira a JQL `ORDER BY` -- so it orders
**every** matching issue and not just the fetched page, at the cost of a round
trip per change. Each sort caches separately, so cycling back to one you have
already seen is instant. GitHub and GitLab sort by fewer of these: GitHub by
`updated` only, GitLab by `updated`, `priority` and `summary`. A sort the
tracker has no counterpart for is refused, and the list shows that refusal in
place of its rows; `s` again moves on. The same key cycles PR state on a PR
list; the pane title says which.

### The row shows what you sorted by

The list pane is half the screen, so there is room for the key, one
more column and the summary. That column follows the sort — assignee when
sorted by assignee, priority by priority, the date by updated — and falls
back to status for `key` and `summary`, which are already on the row. The
title names the sort, so which column is showing is never a mystery.

Priority tints the row whatever the sort: High and Highest in the `warn`
style — yellow and bold, so they still stand out under `NO_COLOR` — Low and
Lowest dimmed, everything else left alone.

### `f` picks a developer

`f` on any issue list rolls what is on screen up into the people it belongs
to, busiest first, with a `(unassigned)` row when there is one. Drilling into
someone shows their issues **within the list you came from** — press it on the
sprint and you get their sprint work, not their whole backlog — keeping the
sort you were using.

It only knows the **fetched page** (50 issues), which its title says. Someone
with no issues in those 50 cannot be picked from there; narrow the list first,
or use the search row.

## Descriptions and comments

An issue's comments are its **newest** fifty, oldest first. On an issue with
more, the comments say how many older ones were not loaded, where they would
be -- `(70 older comments not loaded)` above the oldest shown, a row of its own
on the Comments screen -- and the count reads `50 of 120`. (The one-request
read some Jira servers answer the issue's detail with embeds the oldest page
instead; past it the line says `newer`, after the newest shown.) A pull
request's Comments screen ends with `antler pr comments`' own line when the
host's walk stopped before the end: `(first 100 read; more exist, so the
oldest threads are not here)`, `newest` on GitLab and GitHub.

A pull request's and an issue's detail, and a wiki page (its space, id and
version over its content), are laid out as the Overview lays out its widgets:
the title, then the facts with their labels in one column, then a heading per
section, counted where it lists something.
A value too long for the pane continues under the value, not under its label,
and a check's or a reviewer's under its name, so the columns stay columns.

```
#823  Fix the thing                 PROJ-100  The first ticket

Branch   feature/x → master         Type      Bug
Author   Pat Sample                 Status    In Progress
State    open, draft                Priority  High
Reviews  1/2 approved               Assignee  Ann
Updated  3h ago                     Reporter  Bo

Reviewers (2)                       Description
  approved    Reviewer One          ...
  unapproved  Pat Sample
                                    Comments (2)
Description                         Ann · 2026-09-14
...                                 ...
```

**Every pane says a time one way.** A detail's `Updated`, a comment's or a
thread's head, the comments list, an issue list sorted by `updated`, a
`Needs you` row and a build's start are each, within the last week, an age --
`just now`, `5m ago`, `3h ago`, `2d ago`, the steps the status row counts its
own ages in -- and before that the date in your local time, `2026-09-14`. A
sprint's end is a deadline rather than something that happened, so it is
always the date. The History and Activity panes, and a build's detail, are the
commands' own lines and keep the commands' stamps.

**A pull request's own screen says whether it passed and whether it can
merge.** Its Overview row adds two facts the list pane does not -- `Checks
1 passed, 1 failed` and `Merge conflicted` (or `can merge`, `cannot merge`,
`not decided yet`) -- with a `Checks (n)` section listing each check and a
`Blocked by (n)` section for what the server says stops a merge. They are the
reads `antler pr checks` and `antler pr`'s merge check make, asked when the
pull request is opened and never for a row of a list, where resting on a row
asks nothing. A pull request that is not open has no merge line. Each read
that fails costs its own line -- `Checks could not be read (below)`, with the
reason under its own heading -- and never the rest of the overview or the
banner; `r` asks again. A host that reads no checks says so there, in the
words `antler pr checks` uses. Both are read again whenever the pull request
is -- the list it is on refreshed by `r`, `R` or `tui.refetchMinutes`, or the
pull request itself fetched again once it is older than the refresh interval
-- so a check the timer saw finish does not stay `running` beside it.

Its other rows preview where Enter goes. Resting on **Diff** shows each
changed file with its `+N -M` and the total (`3 files  +40 -12`); resting on
**Comments** shows each thread as the Comments screen lists it, its count on
top. Each is read once, under the screen's own entry, so Enter then opens on
what the preview already fetched rather than asking again. A preview takes no
focus: `Tab` on either row stays in the list and says `a preview -- Enter opens
it`, since commenting, marking and copying belong to the screen Enter opens.

A pull request's description is Markdown on every code host, and is drawn as
an issue description from GitHub or GitLab is: a `## heading` as a heading, a
`*`, `-` or `+` item as a `- ` bullet, a fenced block as written.

The detail pane renders wiki markup the same way `antler issue` does (the
conversion table is in `docs/antler.md`). The pane adds one thing the command
line cannot: a **heading is drawn bold**, with no colour, so it survives
`NO_COLOR`. A heading long enough to wrap keeps the style on every row it
wraps to.

Bold `*text*`, and emphasis generally, keeps its markup characters: the pane
styles whole rows, not parts of one.

## The look

Each pane is drawn in a rounded frame with its title set into the top edge:
`╭─ My issues  12 ───╮`. A list's title carries how many things it holds once
the list has landed, counted as a dashboard tab counts: an empty list reads 0,
a failed one carries no count, and one a cap cut reads `50 of 312` or `50+`. The pane with focus has its frame and title in
the `accent` style and the other pane in `frame` (faint), with the unfocused
pane's rows faint as well, each keeping its own colour so a High-priority row
is still findable. The selected row is marked with a bar at its left edge: `▌`
in the list with focus, `▏` in the one without; the row itself is not
reverse-videoed.

Without colour (`NO_COLOR`, `TERM=dumb`) the hue that says which pane has focus
is gone, so the focused pane is drawn with **heavy lines** instead. Below 80
columns a pane keeps only its title edge and drops its side and bottom borders,
because the four cells two framed panes spend on side borders are too much of a
narrow screen.

## Theme

Every colour and emphasis on screen, bar the detail's current-node reverse
video, is one of thirteen named **styles**, and a `tui.theme` block in your own config
file restyles them. It configures that vocabulary; it does not extend it.

| Style | Built-in | Draws |
|---|---|---|
| `add` | green | an added diff line |
| `del` | red | a removed diff line |
| `meta` | cyan | a diff's hunk headers |
| `ok` | green | the `2/2` badge: every reviewer approved |
| `warn` | yellow, bold | the `needs work` badge, and a High or Highest issue row |
| `attention` | magenta, bold | the `review` badge: a review you owe |
| `muted` | faint | the `draft` badge, a Low or Lowest issue row |
| `match` | bold | nothing draws in it today; it is part of the vocabulary all the same |
| `heading` | bold | the tab row, the prompt and modal title rows, a description's headings, a comment's author line |
| `error` | red, bold | the auth/network banner, a failed fetch, a failed write |
| `dim` | faint | the status line, an empty list's placeholder, the modal's asides |
| `accent` | blue, bold | the frame and title of the pane with focus, the bar on its selected row, the active tab's pill |
| `frame` | faint | every other pane's frame and title, the bar on an unfocused list's selected row |

```json
{
  "tui": {
    "theme": {
      "warn":    { "colour": "1" },
      "heading": { "colour": "4", "bold": false }
    }
  }
}
```

An entry states only what it changes: the `warn` above turns red and stays
bold, and `heading` trades its bold for blue. Each takes three keys —
`colour`, `bold` and `faint` — and what it leaves out keeps its built-in
value.

- **A colour is an ANSI number from `0` to `15`**, or `""` for none. Those are
  the colours your terminal's own theme defines, so a retheme follows the
  emulator's light or dark palette rather than fixing an RGB value over it.
  Names such as `red`, 256-colour numbers and `#rrggbb` are refused.
- **A style that would draw as plain text is refused** — no colour, no bold
  and no faint. That is removing the style in all but name, and it is how a
  High-priority row would go back to looking like every other row.
- **`bold` and `faint` together are refused.** They are one terminal
  attribute at two settings, and terminals disagree about drawing both.
- **An unknown style name is refused**, and so is a bad colour, when
  `antler tui` starts, by the entry's name and before the screen is taken over.
  A misspelt key inside an entry — `color` for `colour` — is refused when the
  config loads, like any other malformed value there.

Under `NO_COLOR` the theme's colours are dropped and its emphasis is kept;
`TERM=dumb` draws neither. The selected row's bar and the focused pane's heavy
frame are glyphs, so they survive `NO_COLOR` too. How a theme is written
down, and why only your own config file supplies one, is in
[docs/configuration.md](configuration.md#the-antler-tui-theme).

## Comment threads

`Comments` under a PR lists **one row per thread** — a root comment and its
replies are one thread, however deep the replies nest. Each row shows where the
thread hangs (`src/auth/login.ts:41`, or `PR` for a general comment), who
started it, how many replies it has, and the opening line:

```
src/auth/login.ts:41   a.developer   (3)   Should this handle the null case?
PR                     reviewer.two         Looks good apart from the naming
```

Selecting one renders **that thread alone**, indented two columns per reply
level with `└─` marking each reply. Long comments wrap inside their own indent,
so nesting survives a narrow pane. `Tab` into that pane and `j`/`k` move
comment-to-comment (not line-by-line) so `c` can target the exact one you're
looking at — see "Writing" below. The pane scrolls to show the whole comment
you land on; one taller than the pane is read a line at a time, and `j` moves
on to the next comment only once the end of this one is showing.

## Issue comments

An issue opens on its `Description` and `Comments` rows (and `History`, below),
the way a pull request opens on its own. A list's detail pane still previews both
together; on the issue's own screen they are split. Resting on `Comments`
shows every comment at once, and `Enter` lists them **one row per comment** —
when (an age within the week, else the date), who wrote it, and its first line:

```
2026-09-14 a.developer Reproduced on the second run.
2026-09-15 reviewer.two Fixed on the branch.
```

Selecting one shows that comment alone, its position (`2/5`) in the pane's
title. A tracker's comments are flat, so there are no threads to nest. Going
there costs no request: the comments are the ones the issue's detail already
fetched, and `r` asks for them again.

## History and activity

An issue's screen has a third row, `History`, and a pull request's a fourth,
`Activity`. Resting on one shows, in the right pane, exactly what
`antler issue history <KEY>` or `antler pr activity <id>` prints — the same
lines, from the same code — oldest first; `Tab` into the pane to scroll a
long one. The one difference is Activity's stamp: the command prints the
RFC 3339 cursor `--since` takes, and the pane prints the minute in your own
zone, `2026-10-14 09:12`, as History does in both.

Both are fetched only when the cursor reaches that row, never while walking
a list: the activity read is the pull request's whole stream, several
requests on a busy one, and a list's preview would spend that on every row
the cursor passed. Once fetched, each is cached like any other detail, and
`r` asks again.

A history's title says how much of it is shown — `3 of 40 changes` when the
server answered with one page of a longer one, and `… more may exist` when it
did not say. A row appears only where the server keeps the thing: the
`Activity` row is absent on a code host with no activity feed.

## Writing

Eleven keys perform a write — nine on pull requests and two on issues — and a
twelfth, `t`, sits beside them and hands over a read; `?`'s in-app help lists
all of them:

| Key | Action | Where it applies |
|---|---|---|
| `v` | approve the PR | the PR list, or any screen under a specific PR (its own menu, Diff, Comments) |
| `X` | request changes ("needs work") | same |
| `u` | withdraw your review | same |
| `c` | comment / reply / inline-comment — see the resolution table below | same, plus Diff/Comments' node selection |
| `e` | edit title and description, in `$EDITOR` | same |
| `m` | merge | same |
| `W` | mark a draft ready for review | same |
| `x` | decline -- or close: the key is labelled with the host's own word, `close` on GitHub and GitLab, `decline` on Bitbucket | same |
| `C` | create a PR: from a branch on the Branches screen; on a PR list, any screen under a specific PR, or a dashboard code section it opens the branches to pick from | the Branches screen, a PR list, any screen under a specific PR, a dashboard code section |
| `I` | create an issue; on an issue's own screen or its comments, with Related pre-filled | issue lists, my issues, JQL results, dashboard issue and notifications sections, an issue, an issue's comments |
| `a` | assign the issue to yourself | My issues, a JQL result, or an issue's own screen |
| `t` | list the moves a ticket can make — a hint, not a write | an issue |

These are gh-dash's letters wherever the two tools do the same thing.
Needs-work and range-select have no gh-dash counterpart, and are `X` and `V`.
A stray `x` cannot decline by itself: decline is one of the writes that needs
the word `yes` typed out.

`W` sends `pr edit --ready` and never `--draft`: this key only ever publishes.
Turning a published pull request back into a draft is `antler pr edit
--draft` at the command line.

`a` asks for nothing but a confirmation; `I`, the other issue write, goes
through `$EDITOR` like `C` (below). `t` is not a write: on an issue it hands
over `antler issue transition <KEY>` with no target -- `list them with:
antler issue transition PROJ-100      [y to copy]` -- the form that lists the
moves the ticket can make and what each one requires, and writes nothing.
`?` lists it under "This screen", not the writes, and `--read-only` does not
refuse it.

Pressing a write key on a row that has what its command needs, on a screen
that does not make that write, shows a status-line hint naming the equivalent
`antler` command (`no write here:  antler … [y to copy]`), with `y` to copy
it. A key the row cannot serve at all -- `m` on an issue, `t` on a pull
request -- says `not available here`.

### `c` resolves by screen *and* focus

`c` is one key with four different targets, chosen by where you are and
whether you've `Tab`bed into the right pane:

| Screen | Focus | What `c` does |
|---|---|---|
| The PR list, or any screen under a specific PR (its own menu, Diff, Comments) | list (not `Tab`bed in) | General comment on the whole PR |
| Comments | list — a thread row is highlighted | Reply to the **root** comment of that thread |
| Comments | `Tab`bed into the pane, a comment node picked with `j`/`k`/`g`/`G` | Reply to **that specific comment** |
| Diff | `Tab`bed into the pane, a line node picked | Inline comment anchored to **that line** |
| Diff | `Tab`bed in, with a range marked by `V` | Inline comment anchored to **the whole span** |
| Diff | list only, nothing picked | Refused: "no line selected -- move into the diff with Tab, then pick a line" |

### Node selection in the right pane

`Comments` and `Diff` are the two screens whose right pane holds **selectable
nodes** instead of plain scrollable prose — one node per comment (any depth in
the thread) on Comments, one node per added/removed/context line on Diff.
Once you `Tab` into the pane:

- `j` / `k` move one node at a time, scrolling to keep the landing node's
  first line on screen.
- `g` / `G` jump to the first / last node.
- The highlighted node is what `c` acts on.

A hunk header or a line the server gave no number (Diff) isn't a node — it
can't anchor a comment, so it's skipped rather than offered.

### Range-select on the Diff

`V` marks a **range** of diff lines, starting at the selected node. `j`/`k`
then extend it — the anchor stays where `V` was pressed and the other end
follows the cursor, so you can extend in either direction. `V` again, or
`Esc`, clears it. Moving to another file clears it too: the row numbers a
range is made of stop meaning anything once the pane's content changes.

The marked rows are drawn reversed **over** their own colour, so a ranged
addition still reads as green.

While a range is showing, `y` copies **the lines' own source** — no `+`/`-`
sign, no line-number gutter, no truncation to the pane's width — and reports
how many it took. The point is a snippet that pastes cleanly. With no range,
`y` copies what the keymap says it does (below): a command the status line
hands over, the error on show, or the antler command that reads the row.

Three things decline rather than doing something surprising, each with a
reason in the status line:

| Where | What happens |
|---|---|
| List focused | "a range is a pane thing — Tab into the diff first". A range is a pane concept; there is nothing in the list for it to anchor to. |
| Any screen but the Diff | "ranges are for diff lines". Only a diff line's node carries the source text `y` copies — a comment node carries an id, so a range there would highlight rows and then yank nothing. |
| Diff still loading | "no diff lines to range over here". |

A range left behind by `Tab`bing back to the list is not drawn, and neither `y`
nor `c` will act on it — a key that acted on something off screen would be
worse than the key doing its usual thing.

### Commenting on a range

With a range marked, `c` anchors the comment to the whole span instead of one
line. Nothing else about the write changes: the same `$EDITOR` flow, the same
modal, with the gate's own `--dry-run` request under `r` before anything is sent, the same
`--read-only` refusal that happens before the editor opens. `c` with no range
is exactly the single-line comment it always was.

The span, its two line types and how many lines it covers appear in the
`$EDITOR` template's header and in the modal title, so what is about to be
anchored is visible before you send it. The marked source is quoted back into
the template as well, unless you started with `--no-quote-context`.

The TUI builds no anchor of its own here -- it hands the range to the code
host's adapter, whose `PrepareAnchor` is `antler pr comment --line-to`'s own.
If the range is not one the host can anchor -- the two ends in different hunks,
say -- the refusal is in the preview you are reading, and nothing is sent.

### The confirmation modal, and its two levels

Every write opens a modal and runs the write's own dry-run in the background,
through the command's adapter and gate. Once the preview lands the modal says,
first, what will happen -- the action (`Comment on pull request #823`), where
(`in PROJ/repo-one on <host>`, the host the gate's request goes to), anything
the gate or the planner said (a create's summary, a reviewer warning, the
`target:` line), and the text that will be sent as you wrote it, line breaks
and quotes and all, wrapped rather than cut. A write with no text says what it
changes (`Your review becomes: approved.`, `The pull request is merged.`).
Taller than the screen can spare, it scrolls (`↑`/`↓`). Under it,
`Preview — nothing sent yet.` and `r: show the request`: `r` adds the request
itself -- method, URL, body -- exactly as the gate printed it, so what you
read there is what is sent; `r` again hides it. The words come from the same
write the send is made from and from that preview, never from a second
reading of either. Confirmation has two levels depending on how reversible the
write is:

- **Reversible** (approve, needs-work, withdraw, comment, reply, inline
  comment, edit): press `y` (`press y to send · Esc cancels`). `Y` is ignored
  here, because it copies a URL everywhere else and a copy keystroke must
  never send a write; so is Enter, which drills in everywhere else.
- **Irreversible** (merge, decline or close, create): type `yes` and press
  Enter (`type yes and press Enter to send · Esc cancels`). Backspace
  corrects a typo; a wrong word clears and the prompt says
  `type yes to send — Esc cancels`, rather than keeping the bad partial text
  with nothing said.

A write that reaches an organisation other than the project's primary -- on a
row a `from` section or a notifications section read from another bound
organisation, or on a section with no `from` when `--for` narrowed the run to
one -- shows the `target:` line among what the gate said, above the prompt, naming the organisation,
its source and its host, before either level asks you anything. See "Which board, and whose rows" above.

`Esc` cancels at any point before the write is sent — while the preview is
still loading, or once it's showing and waiting for `y`/`yes` — and `Ctrl+C`
does exactly what `Esc` does in every state of the modal (it does not quit
the program from under a write you are being asked about; nor does `q`,
which is a letter in a typed `yes`). Once you've
confirmed, the write is in flight: `Esc` closes the modal but cannot recall
the request (nothing here can interrupt an HTTP call mid-flight — see
"Errors" below for the same limit on reads). Its outcome is not lost: when it
lands, the status line says `comment on #823 sent` or `… failed: <reason> —
press ! to see it` and holds it until your next key, a success still forgets
what it made stale and refreshes the screen (when another confirmation is
open by then, closing it shows the refreshed list), and a failure keeps the
text as a draft. Quitting while it is still out keeps the text too.
Only one confirmation is open at a time, but a write you closed with `Esc`
while it was sending is still in flight, and nothing waits for it before the
next one you confirm is sent.

Once a write succeeds, the modal says so in one line -- the action and `done`
(`approve done`, `comment done`), with any warning the code host's adapter
gave under it -- and waits for any key to close; the underlying list and
detail cache are already invalidated by then, and closing it reads the screen
again, so the screen you return to reflects the change without a manual `r`.
A create is the exception: it closes the modal and opens what it made, the
new pull request or issue, with `created PR #<n>  <url>` (or `created
<KEY>`) on the status line.

A fallback the code host's adapter took is said too, where `antler` prints it
on stderr: on Bitbucket, a verdict whose user slug could not be found is
addressed by your login instead, and the confirmation, the result (or the
failure) and a late outcome on the status line all carry its
`warning: no user slug for ...` line, rather than looking like any other
verdict.

### The `$EDITOR` flow

`c` (comment, reply, inline comment), `e` (edit), `C` and `I` (create) all need
free text, and all of it goes through your editor, git-commit style. The
editor is chosen as git chooses one, without git's own settings: `$VISUAL`,
then `$EDITOR`, then `vi`. It is run as git runs it, as a shell command with
the file as its last argument (`sh -c '<editor> "$@"'`), so `code --wait`,
`subl -w` and `emacsclient -t` work, and so does a quoted path with a space in
it. On Windows there is no shell in between: the value is split on spaces, so
`code --wait` works but a program whose own path holds a space cannot be named
there. An editor that cannot be started at all says so on the status row --
`could not start the editor "code --wait" (not found)` -- while one that ran
and exited non-zero is a cancel, as quitting it is.

- Every template is cut at git's scissors line,
  `# ------------------------ >8 ------------------------`: everything above
  it is sent exactly as written, `#` lines included -- a Markdown heading, a
  `#123` or a Jira `# numbered` item survives -- and everything from it down
  is dropped.
- For `c`, you write above the scissors line, where the cursor opens. Under
  it are the instructions and, for a reply or an inline comment, the parent
  comment or the marked lines quoted as `# >` context (skip that with
  `--no-quote-context`); none of it is sent.
- For `e`, the current title and description are above the scissors line as
  they stand, so what you save is what is sent, and a description you leave
  alone goes back byte for byte. A description that itself holds the
  scissors line is refused, since the cut would lose what follows it; edit
  it with `antler pr edit -d -` instead.
- An empty buffer (nothing above the scissors line, or you deleted it all),
  or one saved unchanged -- which is what quitting the editor looks like --
  aborts with "nothing written -- cancelled". Nothing is sent.
- Text you typed only under the scissors line -- after the instructions, say
  -- is not lost: the editor opens again on it with a `# error:` line saying
  to write above the line, and the status row says the same. Move the text up
  and save to send it, or quit unchanged to cancel.
- For `e`, `C` and `I`, the **first line is the title** (an issue's summary), the rest is the
  description — same shape as a git commit message.
- The buffer lives in a `0600` temp file for the life of the edit only, and is
  removed whether the edit succeeds, fails, or is aborted.
- What you typed is not lost when the write does not go out. If the preview
  refuses it (an anchor the server will not take) or the server does (a 409,
  a timeout), the failed modal offers `e: reopen in editor`: the editor opens
  on your text with the reason under the scissors as `# error:` lines, as for
  a refused create -- fix it, or delete the `# error:` lines and save to send
  it again. The text is kept as a draft before that editor opens, so quitting
  it unchanged, or an editor that will not start, still leaves it there
  (the same goes for a create the planner refused, or whose header the
  template refused, whose editor reopens by itself). Close the modal instead, or cancel the confirmation with `Esc`,
  and the text is kept as a **draft** in `~/.local/state/antler/drafts/`
  (`$ANTLER_STATE`'s directory, mode 0600); the status row says where. Only
  what is above the scissors line is kept -- never the quoted context, which
  is the server's. The next `c`, `e`, `C` or `I` on the same target -- the
  same pull request, comment, diff line, branch or issue, in any clone of
  the same organisation -- opens the editor on the draft, with a note under
  the scissors. Quitting unchanged keeps it for later; deleting everything
  above the scissors line and saving discards it; a write that goes out
  deletes it. A draft whose write may have reached the server anyway -- one
  still sending when you quit, or a send that ended in "It may have landed"
  -- says so first: `# This write may have gone out; check before sending.`
  Look at the pull request before you send it again, or it is posted twice.
- A draft of an `e` is different, because an edit replaces the description
  rather than adding to it: it is offered only while the pull request's title
  and description are still what you edited. If someone changed them since,
  sending your old draft would put their text back to yours. So the editor
  opens on the pull request as it stands now, the note under the scissors
  says where your draft is, and so does the status row (`a draft from before
  the description changed is in drafts/<file>`). Copy from it what you still
  want. It is never deleted for you, and text you leave unsent from this
  edit is kept beside it, not over it: each draft of an edit is kept against
  the text it was edited from, so this one is offered while the pull request
  still reads as it does now, with the older one still named under it.
  `e` on a failed edit holds to the same rule: it keeps your text, reads the
  pull request again, and reopens your text only if the title and
  description are still what you edited; if they changed (a 409 is often
  that), the editor opens on the pull request as it stands, your text named
  as the older draft. If it cannot be read again, nothing reopens, and the
  status row says where your text is -- unless no draft could hold it (no
  state directory, or the save failed): then the editor reopens on your text,
  since it is the only place left for it, with the failure and "whether its
  title and description changed since the edit is not known: sending
  replaces them" under the scissors. The same holds when the pull request
  moved to a description the editor cannot open.

`$EDITOR` runs **before** the confirmation modal, for a write that needs typed
text (`c`/`e`/`C`/`I`). Under `--read-only`, neither one runs: the refusal happens
before the screen is even asked to build the request, so the editor never
opens and nothing you might type ever exists on disk.

A create is planned exactly as `antler pr create` plans one: the pull request
targets the repository's default branch, the server's default reviewers are
added (without you), and a branch that is not on the server, or that is the
default branch itself, is refused before the modal asks for confirmation. The
modal shows `antler pr create`'s own summary, the title and description it will
send, and the gate's request under `r`; what it shows is what is sent.

`C` opens a template rather than a blank buffer. Its header is pre-filled
with what `antler pr create` would pick, as text you can change:

    Target: develop
    Reviewers: c.dev, d.dev

    <title>
    <description>
    # ------------------------ >8 ------------------------
    # (instructions)

What you save is what is sent. Delete a reviewer and they are not added;
empty `Reviewers:` and nobody is. The pre-filled reviewers are the defaults
for the pre-filled target; delete the line and the server's defaults for
whichever target you choose are used. `Groups:` adds reviewer groups where the
host has them.
Everything above the scissors line is kept verbatim, so a `#` heading or a
Jira `# numbered` item in the description survives. Everything below it is
ignored. A misspelt header key, or a refusal from planning (an unpushed
branch, a target equal to the source, the host unreachable), reopens the
editor on your text with the reason under the scissors, as `# error:` lines.
Fix what it names and save. To send the text again as it is -- the refusal was
the network's, not the text's -- delete the `# error:` lines and save: saving
the buffer unchanged is what quitting looks like, so it cancels. Quit without
changing anything, or empty the title, to cancel. A further refusal replaces
the last one rather than piling up under it. When the create succeeds, the new pull request opens, and the
status line carries its number and URL.

`I` does the same for an issue. Its header is `Project:`, `Type:`,
`Parent:`, `Assignee:`, `Labels:`, `Related:`, `Link-Type:` and `Field:`
(`Type:`, `Parent:` and `Field:` only where the tracker has issue types),
pre-filled with the project, a type to start from and, under the scissors,
the types the project has and the fields that type requires beyond the
summary. `Related:` and `Field:` can be repeated; `Field:` takes what
`antler issue create --field` takes. On an issue's own screen, or its comments,
`Related:` is that issue, `Project:` is its project rather than the configured
one, and the instructions say how to make the new one its sub-task instead. The planning is `antler issue create`'s, so a missing
required field or a sub-task without a parent reopens the editor with the
reason, and a successful create opens the new issue.

## Keymap

The letters follow [gh-dash](https://github.com/dlvhdr/gh-dash) wherever the
two tools do the same thing. `?` opens this same list on a screen of its own,
generated from the keymap tables — so the in-app help and the program cannot
disagree, and this table is the one that can. It starts by saying what a
newcomer is likeliest to guess wrong: `h` and `l` switch sections (the tabs),
while `←` and `→` go back and in, as `Esc` and `Enter` do -- not vim's left and
right. It is read in the detail pane, 38 cells at 80 columns: a key whose
description is too long for it continues under the description, never under
the keys, and no word is cut.

| Key(s) | Action |
|---|---|
| `j` / `k` / arrows | move down / up (or node-to-node, in a pane with nodes) |
| `Enter` / → | drill into the selected row; on a CI row, open the build's own screen; on the Overview, a widget's title opens the widget full screen and a row opens its item |
| `d` | open the Diff row a pull request's own menu already offers; on any list screen -- including the PR list, which is where gh-dash's own `d` habit presses it -- it refuses instead (`d: no Diff on this screen -- open a pull request, or go back to its menu`), and on a screen with no further row to open at all it says so (`d: nothing to open here`) |
| `Esc` / ← | back up one screen, landing on the row and in the pane you left — or, with a range marked on the Diff, clear the range and stay put |
| `h` / `l` | the previous / next tab, from any depth, wrapping at either end; each tab keeps its own history. With no sections they say so |
| `g` / `G` | jump to top / bottom of the list (or first / last node) |
| `Ctrl-D` / `Ctrl-U` | half-page down / up |
| `Tab` / `Shift-Tab` | switch focus between the list pane and the detail pane; on the Overview, the next / previous widget; in a board's Columns view, the next / previous column |
| `←` / `→` | in a board's Columns view, the previous / next column (elsewhere back / drill in, as `Esc` / `Enter`) |
| `/` | search: prompt for text, then match the focused list's labels or the focused pane's lines (see below) |
| `n` / `N` | repeat the last search, forward / backward, wrapping at either end |
| `0` | the system menu, on top of the screen you are on; `Esc` comes back to it. With no tabs it resets to the landing menu |
| `1` / `2` / `3` | open the Issues / code host / wiki menu on top of the screen you are on; on a menu they replace it, so one `Esc` returns. With no tabs they reset to that system's menu. The code host's menu is titled with its own name -- GitHub, GitLab or Bitbucket -- and the wiki's with its source's -- Confluence, or GitLab wiki |
| `s` | cycle the filter: PR state on a PR list, sort order on an issue list; elsewhere it says so |
| `f` | on an issue list, pick an assignee from the issues on screen; on a Jira board, narrow it to one person's cards |
| `F` | on a Jira board, pick a quick filter (Jira Data Center serves none, and says so) |
| `b` | on a Jira board, switch between the Columns and the List view; remembered per board |
| `r` | refresh the screen you're on — drops both the list's cache entry and the selected row's detail entry, then re-fetches both, and gives a throttled key its retries back |
| `R` | refresh everything (clears the whole cache, and any error banner with it), and refetch every dashboard section |
| `o` | open the selected row on the real server, in your browser |
| `Y` | copy the selected row's URL — the one `o` would open |
| `i` | copy the selected row's id: a pull request's number, an issue's key, a page's id |
| `V` | on the Diff, mark a range of lines from the selected one; `j`/`k` extend it, `Esc` clears it |
| `y` | copy the marked range's source; or the command a hint on the status line offers; or, while an error is on show (the banner, a failed write, a panel's, the error view -- on the Overview too), the whole error, every line of it; or failing those the antler command that reads the row -- `antler pr 823 --repo PROJ/repo-one`, `antler pr diff 823 ...` on a pull request's Diff row, `antler issue PROJ-100`, `antler page 12345 --space ENG`, with `--for` on another organisation's row. A row no command reads says `nothing to copy here`. See [The clipboard](#the-clipboard) for where it goes |
| `p` | hide the detail pane and give the list the whole width; `p` again brings it back |
| `?` | this help, as a screen of its own on top of the one you are on -- the same on every screen, the Overview included; `?` again or `Esc` closes it, back on the row and pane you left. It opens with the help focused, so `j`/`k` scroll it, and brings a hidden detail pane back. It is in the code host's own words: `2` is its name, `x` its verb |
| `!` | the error on show -- a panel's, the row's -- or else the last one raised anywhere, in full, in a detail pane of its own; `y` copies it, `Esc` goes back |
| `q` | quit |

`h` and `l` are gh-dash's previous/next section; back and drill-in are
`Esc`/← and `Enter`/→. `0` is not a gh-dash key — gh-dash has no menu, its
views being its sections — but the digit beside the `1`/`2`/`3` that open
each system's menu. `p` is gh-dash's preview toggle. `P` is bound to nothing:
gh-dash uses it to move the preview to the bottom, a second layout this does
not have.

Write keys — see "Writing" above for the full resolution rules, the modal, and
the `$EDITOR` flow:

| Key | Action |
|---|---|
| `v` | approve the selected PR |
| `X` | request changes ("needs work") on the selected PR |
| `u` | withdraw your review |
| `c` | comment on the PR, reply to a comment, or comment on a diff line — resolved by screen and focus |
| `e` | edit title and description in `$EDITOR` |
| `m` | merge |
| `x` | decline -- or close: the key, its confirmation (`Close pull request #823`, `The pull request is closed.`) and its outcome (`close done`) are in the host's own word, `close` on GitHub and GitLab, `decline` on Bitbucket |
| `W` | mark a draft ready for review |
| `C` | create a PR: from a branch on the Branches screen; on a PR list, any screen under a specific PR, or a dashboard code section it opens the branches to pick from |
| `I` | create an issue in `$EDITOR`; on an issue's own screen or its comments, related to it; also on a dashboard notifications section |
| `a` | assign the selected issue to yourself |

And one key that is not a write, though it sits beside them: `t` hands over
the command that lists the moves a ticket can make. `?` lists it under "This
screen".

The row decides, not the screen: a key the row cannot serve says "not available
here" rather than inventing a command — so `t` on a PR and `m` on a ticket both
decline. This is the same rule `o` already follows to pick a URL.

**The host decides too.** A key the code host cannot carry out is refused the
moment it is pressed, in one line naming the host, before any confirmation
opens: on GitHub `u` (GitHub has no way to withdraw a review) and `W` (a draft
is marked ready only through GitHub's GraphQL API, which antler does not
speak), on GitLab `X` (GitLab records no needs-work verdict) -- `GitHub cannot
withdraw a review, so u is not offered here`. `?` still lists them, saying
`not on GitHub`. What a host can do is what its adapter declares, never a
list of host names here.

Every command a hint hands over is a real `antler` command, spelled as you
would type it (`antler pr approve 823 --repo PROJ/repo-one`).

`t` deliberately prints `antler issue transition <KEY>` with no target: run like
that it *lists* the ticket's available moves and their required fields, and
writes nothing. You need to see the options before you can name one. Being a
read, it does the same under `--read-only`.

`--read-only` turns all of the above off — every one of these keys prints the
equivalent `antler` command and offers `y` to copy it, instead of opening
`$EDITOR` or the confirmation modal.

### Moving around

The detail pane always shows the row the cursor is on. The highlight moves the
instant you press a key, but the *fetch* waits 150ms for the cursor to stop —
so holding `j` down a long list costs one request for the row you land on, not
one per row you pass. A row you have already visited comes straight back out
of the cache.

`p` hides the detail pane and the list takes the whole width. While it is
hidden nothing is fetched for it — walking a list costs no detail requests at
all — and focus stays on the list: hiding it hands focus back if the pane had
it, and `Tab` will not move focus onto a pane you cannot see. `p` again shows
the pane and fetches the row the cursor is on then; `?` shows it too, since the
help is drawn there.

Drilling in with `Enter` always starts you on the child screen's first row, with
focus on its list, and `Esc` puts the cursor back exactly where you left the
parent list — and focus back in the pane it was in. (If the detail pane has
been hidden with `p` meanwhile, focus lands on the list.)

**The mouse is yours unless you ask for it.** `antler tui` does not capture
the mouse by default, so a plain drag selects text the way it does in any
other program -- an error, a key, a line of a description -- and the wheel is
whatever your terminal makes of it (many turn it into arrow keys, which move
the cursor). Set `"tui": {"mouse": true}` in your config, or start with
`antler tui --mouse` for one run, and **the wheel scrolls the pane under the
pointer** instead, whichever one has focus: over the list it moves the cursor
a row per notch, as `j`/`k` do; over the detail pane it scrolls the detail
three lines and leaves the selection alone. A wheel over the status bar, or
while a modal or prompt is open, does nothing. Capture has one cost: **a plain
drag no longer selects text**. Most terminals let a modifier-drag select
anyway -- commonly Shift, Option in iTerm2; check your terminal's own
setting. Nothing but the wheel reads the mouse: a click does nothing either
way.

`Esc` on a screen still waiting for a fetch goes back without waiting for it.
It cannot abort the request — nothing here can interrupt an HTTP call
mid-flight — so the request finishes in the background, and its answer lands
in the cache, ready for the next time you go there.

### The clipboard

`y`, `Y` and `i` put what they copy on your clipboard by the first route
that takes it, and the status line says which -- `copied: antler issue
PROJ-100 (via wl-copy)`:

- On a Mac, `pbcopy`.
- Elsewhere, the first of `wl-copy` (Wayland), `xclip` and `xsel` (X11)
  that is on your `PATH` and takes the text. One that is there but fails --
  `wl-copy` outside a Wayland session, `xclip` with no display -- is passed
  over for the next.
- When none does, or **the session is remote** (`$SSH_TTY` or
  `$SSH_CONNECTION` is set, where a program would fill the remote machine's
  clipboard rather than yours), the text is handed to your terminal as an
  **OSC 52** sequence, which sets the clipboard of the machine you are
  sitting at, through any number of SSH hops: `(via the terminal, OSC 52)`.
  It goes out as part of the program's own frame, so it cannot tear what is
  on screen. Most terminals honour it (iTerm2, kitty, WezTerm, Alacritty,
  foot, Windows Terminal; some ask first or need it allowed in their
  settings); inside tmux, `set -g set-clipboard on` lets it through. A
  terminal that ignores it leaves the clipboard as it was, and the status
  line cannot know that -- it says which route was taken, not that it
  arrived.

### PR state filters

`s` on a PR list cycles the state filter, which the pane title shows in
brackets — `acme-web  (all-open)`:

`all-open` → `open` → `draft` → `merged` → `declined` → `closed` → `all` → back
to `all-open`.

These are `antler`'s own `--state` names and they mean the same things, including
the Bitbucket quirk that a draft is an `OPEN` pull request with `draft: true`
rather than a state of its own (so `open` excludes drafts, `draft` is only
drafts, `all-open` is both) and that `closed` is a merge of two fetches,
`MERGED` and `DECLINED`. Each filter caches separately, so cycling back to one
you have already looked at is instant.

### Search

`/` **resolves by focus**, the same way `c` does: with the list focused it
matches the current list's row labels, and once you have `Tab`bed into the
detail pane it searches that pane instead — an issue description, a PR's diff,
a Confluence page's body. `n` and `N` repeat the last query forward and
backward in whichever of the two has focus, wrapping past either end.

Case-insensitive substring match in both cases; an empty query (just pressing
Enter) cancels rather than matching every row, since `""` is a substring of
everything. `Esc` or `Ctrl+C` closes the prompt and says `cancelled`; while
it is open every other key, `q` included, is typed into it. Pressing `n`/`N`
before any `/` search has run reports "no active search" rather than doing
nothing silently.

**Every prompt edits like a shell's line** -- `/`, the JQL row, `Open
issue...` and the wiki's search alike. `←` and `→` move the cursor, `Home`
and `End` (or `Ctrl+A` and `Ctrl+E`) go to either end, `Backspace` deletes
before the cursor and `Delete` under it, `Ctrl+W` deletes the word before the
cursor and `Ctrl+U` clears the line; typing goes in at the cursor. A line
longer than the row scrolls to keep the cursor on screen, with `…` at
whichever end has more, so the end of a long query -- the part being typed --
is always in view. `Enter` hands over the whole line wherever the cursor is.

A pane search matches the pane's **already-wrapped** lines, which is what is
on screen — so a match straddling a wrap boundary is not found. Matching rows
are emphasised where they sit rather than the cursor jumping into the text: the
pane has no cursor of its own except the node selection, and moving that would
change what `c` would act on.

## `--fixtures`

`--fixtures DIR` answers every request from a directory of **recorded
responses** instead of the network, so you can try every screen without a
server or a token. It sets `$ANTLER_HTTP_REPLAY`, the same seam `antler`
itself replays through. No network call is made and no credential is read. A
request the directory does not answer fails loudly rather than showing an
empty screen. While the seam is set -- by `--fixtures` or by anything else, a
repository's agent settings among them -- the status row leads with `REPLAY:
not live` (`RECORDING` under `$ANTLER_HTTP_RECORD`), which a narrow terminal
cuts only after everything else on the row.

**Writing is refused while the seam is set**, by the confirmation gate itself.
A write key still opens `$EDITOR` where it needs text, but the confirmation's
preview is the gate's own `--dry-run`, and the gate refuses it: the modal
shows `refusing to run a write command under ANTLER_HTTP_REPLAY or
ANTLER_HTTP_RECORD: the fixture seams cover reads only`, and there is nothing
to confirm (a create reopens `$EDITOR` with that sentence under the scissors
line instead). A write whose adapter reads something first can fail one step
earlier, on a recording the directory does not hold. Either way nothing is
sent.

**Trying it from a checkout.** The repository carries four recorded corpora,
each answering for the profile written beside it:

| Corpus | What it answers | Profile |
|---|---|---|
| `tests/fixtures/replay/` | Jira, Bitbucket and Confluence Data Center | inline in `dev/tui-walk.py` (`WALK_PROFILE`) |
| `tests/fixtures/replay-github/` | GitHub.com: issues and pull requests of two repositories under one organisation | `tests/fixtures/replay-github/profile.json` |
| `tests/fixtures/replay-gitlab/` | gitlab.com: issues, merge requests and the wiki of two projects, one in a subgroup | `tests/fixtures/replay-gitlab/profile.json` |
| `tests/fixtures/replay-jira-cloud/` | Jira Cloud and Confluence Cloud on one site, with no code host | `tests/fixtures/replay-jira-cloud/profile.json` |

A corpus keeps one directory per screen, and `--fixtures` reads exactly one
directory, so let `dev/tui-walk.py` flatten one for you: `--keep` leaves the
flattened directory and the profile behind, and says where.

```sh
python3 dev/tui-walk.py --bin "$PWD/bin/antler" --keep                   # the Data Center corpus
python3 dev/tui-walk.py --bin "$PWD/bin/antler" --keep \
    --corpus tests/fixtures/replay-github                                # likewise -gitlab, -jira-cloud
```

Then browse it, with the walk's own settings and the organisation its profile
names (`walk`, `walk-github`, `walk-gitlab`, `walk-cloud`):

```sh
ANTLER_PROFILE_PATH=<kept>/profiles ANTLER_CONFIG=<kept>/config/config.json \
  ANTLER_PROJECT=walk antler tui --fixtures <kept>/r --read-only
```

The Data Center corpus was recorded and scrubbed; the other three are
synthetic, written in each API's shape, with hosts that are the public API
hosts themselves (`api.github.com`, `gitlab.com`) or a name under `.invalid`.
antler reads no boards on Jira Cloud, so the Cloud corpus's Issues menu
offers no **Boards** row. What the walk itself checks is in
[docs/architecture/tui.md](architecture/tui.md#the-pseudo-terminal-walk).

## Errors

A failed **read** is cached under the key it was for, and drawn where that
key is shown: a list that failed shows `error: ...` in place of its rows, and
a detail pane shows its own. It is not asked for again until `r` (this list)
or `R` (everything) -- an uncached failure would be re-sent every time
anything else landed.

The red banner above the status line is for the failure that is **on show**,
and goes as soon as it is not:

| Failure | Banner |
|---|---|
| The current list's own read | Up while that list is on screen; gone when you leave it |
| The detail of the row the cursor is on | Up while the cursor is on that row; gone when it moves -- coming back shows the error in the pane, not the banner |
| A read for a row or screen you have already left | None: it is cached and drawn when you go back there |
| The host did not answer, something that was not the API answered (a sign-in page, as when the network path to a company server is down), or the credential was refused (401) | Up wherever you go, because every read will fail the same way -- until any read succeeds again, or `R` |

A 404 is an ordinary failure: one missing issue says so for that issue, and
never reads like a dead credential. A 429 is retried by itself twice before it
is reported (see Caching).

A **write**'s failure is shown in the confirmation modal, in `antler`'s own
words -- the TUI calls the same adapter and gate the command does, so a refusal
the command would print (a non-OPEN PR, a merge conflict, a bad diff anchor)
reads the same here. It is wrapped to the modal's width over as many lines as
it takes, its own line breaks kept; taller than the room the screen can spare
the modal, it scrolls (`↑`/`↓`, and `j`/`k` where nothing is being typed), and
the last line shown ends in `…` while there is more. `y` copies all of it.

**Every error can be read whole.** The banner is one line, cut with `…`; a
list's own error row, and an Overview panel's, wraps into the rows the list or
panel has spare, and a cut says so with `…`. Wherever an error is on show --
other than as the row under the cursor, which is the error itself -- the
status row's keys lead with `! error`: `!` opens it -- the panel's or the row's the
cursor is on, else the last error raised anywhere, a write's included -- in
full, in a detail pane of its own, where `y` copies it and `Esc` comes back.

## Caching

Every fetched screen is cached in memory for the life of the process — never
written to disk, never shared across runs. There is no time-based expiry
for a list; the cache entry's age is what the status row shows (`3 rows, 3m
ago`), and `r` / `R` are how you force a re-fetch. A detail is dropped when a
landing list says its row changed, and a pull request's detail is also fetched
again when you select its row once it is older than the refresh interval (see
"The dashboard") — but never what an open screen is listing, never a cached
failure, and nothing while the detail pane is hidden. The one timer is the
dashboard's optional refetch, `tui.refetchMinutes`, which covers the
dashboard's sections and nothing else. Killing `antler tui` and starting it
again starts with an empty cache. Entries are kept per organisation, so two
organisations' `#823` are two entries.

**A refresh that fails keeps what you had.** When `r`, `R`, the refetch
timer, a write's invalidation or an expired detail asks for something again
and the asking fails -- a network blip, a server's 5xx -- the rows it had stay on
screen, marked rather than replaced by the error: the status line reads `12
rows, 7m ago; refresh failed 2m ago — ! for why` (the first age is the last
read that landed, the second the failure), a tab behind the one on show
counts `(12!)`, a detail pane's title says `· refresh failed 2m ago` (cutting
the pane's own title to make room, down to its first eight cells), and on
the Overview each widget's last row and the header say `refresh failed 2m
ago` while the header's `refreshed` keeps the age of the last success. `!`
opens the failure in full; no banner covers rows still worth reading. A read
that lands clears the mark. Only a first read that fails -- nothing to keep
-- puts the error where the rows would be. An issue's comments
are kept the same way; read for the first time and failing, they are a
`Comments could not be read` section under the description, and the error on
the issue's Comments screen, never `(no comments)` -- and, being an extra
beside a description that arrived, they never raise the banner.

**A 429 is the one exception, because it means "ask again shortly"** -- and
so does a 403 that carries `Retry-After` (GitHub's secondary rate limit),
which is treated as a 429 everywhere below.
Underneath, the HTTP client has already asked up to three times — `antler`'s
"One HTTP path" rail, documented in `docs/architecture/rails.md` — before the error ever
reaches the browser; what follows is a second, slower layer on top of that
one. It is cached like any other failure — without that, every message that
lands would re-issue the read against a server already saying no — but it is
not left there. The
browser waits the delay the host asked for (five seconds if it asked for
none), drops the entry and reads it again, **twice**. While it is waiting
the status line reads `throttled; retrying in <wait>` (`retrying in 5s` in
the common, no-header case); once both attempts are spent it reads
`throttled -- r to retry`, and `r` both re-reads and gives that screen two
more automatic attempts. A write is never retried by either layer: it is
throttled once, says so, and waits for you to run it again.

For one key a host keeps throttling at its 30-second ceiling, the composed
worst case is the client's own three attempts with two 30-second waits, then
a 30-second tick and a reload that repeats that same three-attempt cycle,
twice more -- nine requests and about four minutes of waiting between them --
up to roughly eight and a half minutes if the host takes the full 30-second
timeout to answer each one -- before the status bar reads
`throttled -- r to retry`, during which the browser stays usable throughout
and the host is already narrowed to one request at a time.

A successful write invalidates only what it could have changed — a comment
drops the PR's comment cache, a review/merge/decline drops the PR and its
list, an edit drops the PR, a create drops the branch list and the PR list —
never the whole cache, so the rest of what you were looking at doesn't
re-fetch and doesn't lose your place.
