# `antler tui` architecture

Moved out of `CLAUDE.md`. Read this before touching `internal/tui`.

## `antler tui` architecture

A terminal browser over the same systems, in `internal/tui`, built on bubbletea.
It reads every configured role and can write to pull requests, plus the one
issue write (`a`, assign to yourself) that needs no prose and no field
lookup, through whichever tracker fills the issues role.

It was a single 2800-line curses file, `bin/antler-tui`, which located `antler-py` on
PATH and imported it. That is why the Python implementation stayed installed
after the cutover, and it is gone now. The keymaps were diffed mechanically
before the deletion — 24 navigation actions and 11 write actions, identical.

**Seven rails were load-bearing in the Python file**, none of them obvious. The
port did not simply inherit them: three changed status, and the changes are
recorded below rather than left to be inferred from the code. The four that
carried over unchanged, stated as Go facts:

- **`Screen`'s rows are computed on every reload, not once at construction.**
  Computing them once leaves every list permanently empty on first visit,
  because the fetch that fills the cache lands afterwards.
- **`--read-only` restores the original read-only promise exactly.** The flag is
  checked before a screen's action handler is called at all, so it is the one
  lever back to that promise in full rather than a softened version. A write
  needing `$EDITOR` text never opens the editor under it either: nothing about a
  write runs, not even the part that only gathers text. The write entry point
  checks the same flag again, as a second line of defence for a caller that
  reaches it directly.
- **The agent warning is stronger for the writes, not weaker.** Hanging on a
  keystroke that never comes was already bad when there was nothing to lose; the
  process stuck waiting is now one that can approve, merge or comment on a pull
  request. `skills/antler/SKILL.md` and `AGENTS.md` both carry both reasons, and
  `CLAUDE.md` requires both kept in both files.
- **The TUI never becomes a second implementation.** That is the invariant, and
  it is not the same as "the CLI never changes" — which is how the rule used to
  be written, until `pr-comment --line-to` made it false. What it protects: a
  write means matching the confirm/`--dry-run`/`--yes`/`--json` contract exactly,
  and where behaviour needs adapting for the TUI, the TUI does the adapting.

  The boundary, for the next feature. **Negotiable**: extending `antler` with a
  capability that is coherent from the command line. `--line-to` is the
  precedent — specified, documented, tested and usable CLI-first, agreed before
  it was built rather than discovered afterwards. `WikiToLines` is the second:
  the row/style shape is what stops the TUI writing a second answer to "is this
  line a heading". **Not negotiable**: hand-rolling a mutating request, or
  reimplementing an anchor, a version echo or a veto check the adapter already
  owns. A ranged comment is the sharpest illustration — three things to get
  wrong, whose failure mode is a comment the server accepts and silently
  orphans, and they live in exactly one place.

A lifted rail that is not written down becomes an undocumented precedent, so the
reasoning stays here rather than only in the design doc.


### Where those rails stand in `internal/tui`

Three of the seven rails changed status when `bin/antler-tui` was ported, and the
design requires each change recorded rather than left to be inferred from the
code. The Python file they refer to no longer exists; the reasoning is why each
rail is or is not still needed.

- **Rail 1, "it stays one file", is retired.** It existed because
  `install.sh --copy` copies `bin/*` file by file, so a package beside the
  script would resolve when symlinked and vanish when copied. A compiled binary
  has no such failure mode. `internal/tui` is many files, split on the
  `# ---------- section ----------` banners this file already named as the cut.
- **Rail 2, "only the main thread touches curses", is now structural.** Under
  bubbletea only `View()` renders and a `tea.Cmd` is never handed a terminal,
  so the discipline cannot be broken rather than merely being kept.
- **Rail 4, "the TUI issues no mutating HTTP itself", changed meaning and got
  stronger.** It used to mean: build an argv and run `antler` as a subprocess.
  It now means the TUI holds a `forge.CodeWriter` and calls the adapter, so
  rails 11 and 12 are reached rather than reimplemented. What the subprocess
  gave for free had to become deliberate: the modal shows `write.Call`'s **own**
  dry-run bytes, captured by pointing `write.Gate.Stdout` at a buffer. A
  paraphrase would be a second implementation of the most safety-critical text
  in the tool. Since G-S4 those bytes are under `r`, and what leads is the
  write in words (`confirm.go`): a sentence built from the `writeSpec` the
  send is made from, the host read off the gate's own request line, and every
  other line the gate or planner printed shown as said (`ReadPreview`). That
  is a description of the spec, not a second rendering of the request, which
  stays the gate's bytes; `TestTheModalReadsTheTUIGatesOwnPreview` grades the
  reading against the real gate from internal/cli, since the wording it
  skips is internal/write's and internal/cli's.
- **Rail 5, "`Writer.execute` is reachable from exactly one place", is now
  asserted rather than reviewed.** `writerFor(opts, false)` is the execute
  half, and `TestTheExecuteHalfIsReachableFromExactlyOnePlace` parses the
  package with `go/ast` and fails unless it is called from exactly one place,
  `modal.go`'s `confirmed()`. The check requires the argument to *be* the
  literal `true` or `false`: a variable parses as an `*ast.Ident` just like a
  literal does, so without that it reports "0 call sites" instead of saying the
  rail stopped being checkable.

- **Rail 5 covers TWO writer factories now, not one.** `writerFor` is the
  code host's; `issueWriterFor` is the issue tracker's -- whichever tracker
  fills the issues role, for an assign and a create alike -- which has
  no forge adapter to hold it, so
  `tui.IssueWriter` is declared in `internal/tui` and satisfied in
  `internal/cli`, where `write.Call` and the gate live.
  `TestEveryWriterFactoryIsCovered` fails the build if a third one is added
  and not listed, because a rail that passes by not looking is worse than one
  that fails.

Where the screens' seams are, since plan 2:

- **Everything a screen needs that is a policy question is handed in through
  `Options`**, never answered a second time here: the configured repositories
  and project, the Jira project, `issuesJQL` and `mineJQL`, the sort table,
  the bare-words-to-CQL rule, and the URL a `o` opens for an issue or a page.
  A pull request needs no URL handed in -- the model already carries the one
  its own adapter built.
- **A dashboard section's query is handed in too, through two more
  `Options` seams.** `SectionIssues` builds an issues section's
  `tracker.Query` through the builders of the command it mirrors (`antler mine`,
  `antler issues`, `antler issue query`), in the form this tracker reads -- JQL
  where the tracker speaks it (`Speaks(tracker.LanguageJQL)`), the
  structured fields where it does not --
  because `internal/cli` owns both the query language and which form a
  tracker is sent, and a second copy here is how a tab and its command come
  to answer differently. `RepoFor` resolves a repository a code section
  names the way `--repo` resolves one, because which repository a settings
  name means is resolution, and this package must not hold a second answer
  to it; a section naming none covers `Options.Repos`.
- **A create is planned in `internal/cli`, once, in the modal's preview.**
  `Options.PlanPRCreate` is `antler pr create`'s own `planPRCreate` -- the
  default target, the `refs/heads/` refs, the default reviewers minus the
  caller, the unpushed and same-branch refusals. The plan rides on the
  `writeSpec` to the execute half, which sends `PRPlan.Intent` and refuses a
  create without one. The TUI used to call `CreatePR` with none of this and
  sent an empty target; planning at execute instead would send a request the
  user never saw. The types are in `internal/create` because both packages
  need them and `internal/cli` imports `internal/tui`.
  `Options.PRCreateDefaults` is the same planning's reads, asked before
  `$EDITOR` opens, so the template's header is the answer as text a person
  can change and what is saved is what is sent. A create template is cut at
  git's scissors line rather than stripped of `#` lines, because stripping
  deletes a Jira numbered list. So are the comment and edit templates, through
  the same `aboveScissors`: they kept the stripping rule, and `e` deleted every
  Markdown heading from a description it pre-filled and never touched. An
  edit's description goes back byte for byte when it was left alone, and one
  holding the scissors line itself is refused before the editor opens, since
  the cut would land inside it. A refusal -- from the header parser or from
  planning in the preview -- reopens the editor on the saved buffer
  (`writeSpec.Draft`/`Reedit`) with the reason under the scissors; an
  unchanged buffer cancels, because that is what vim's `:q` looks like and
  treating it as a submission loops for ever.
  Issue create is the same shape: `Options.PlanIssueCreate` is `antler issue
  create`'s own `planIssueCreate`, which returns the missing-required-fields
  block in a typed error (`missingFieldsError`) instead of printing it, so
  the CLI prints it byte for byte while the TUI reopens the editor on it.
  Both templates are parsed by one `parseTemplate` over a per-template
  `headerSpec`, so the scissors rule and the refusals cannot drift between
  them.
- **Typed text outlives a write that does not go out (G-S1).** Every
  prose write's spec carries its editor buffer and the request that made it
  (`Draft`/`Reedit`), not only a create's, so a failed modal can offer `e`
  and reopen the editor through `withError`. Only a create's PLANNING
  refusal reopens it unasked, as before. A modal closed with that text
  unsent keeps it under `Options.Drafts` -- `antler/drafts` beside the seen
  file, which internal/cli names because this package may not import
  internal/state -- keyed by organisation, action and target
  (`draftRef`), never by clone. A draft holds only what is above the
  scissors line: a quoted parent comment is server content, and the
  editor's temp file for one edit stays the only place that reaches disk.
  It is offered when the same `needsTextMsg` is next asked for, deleted
  when its write succeeds, and discarded by an editor emptied above the
  line; quitting unchanged keeps it.
  A draft kept from a write that may have landed -- in flight at quit
  (`keepDetachedDrafts`), or failed with `transport.ErrMayHaveLanded` --
  carries `may-have-gone-out` in its first line, and is offered under a
  note saying to check before sending (M3): it read as any other draft, and
  sending it again posted a second copy.
  Every reopen -- `e` on a failed modal, a create's planning refusal, and a
  create whose header the template refused (`editedMsg.refused`, which only
  the model can keep, as only it holds the store) -- keeps the draft BEFORE
  the editor opens and opens it as one (`reopenKept`/`reopenText`, I1): the
  modal is gone by then, or there was none, so an unchanged quit or an editor
  that would not start was the end of the text.
  An edit's draft is the exception (C1): an edit replaces the server's text,
  so a draft of one, offered after a teammate's rewrite, became the edit's
  base and a title-only change sent the old description back over the new.
  Its `draftRef.base` is the hash of the title and description the template
  was built on, kept in the draft's first line; it is offered only while the
  pull request's current text hashes the same, and otherwise the editor opens
  on the server's text with the draft's path said under the scissors and on
  the status row. `dropDraft` leaves such a draft alone: it was never offered,
  so what went out was not it. An edit's draft is also NAMED by its base
  (`DraftStore.path`), one file per version of the text: with one file per
  action and target, the newer edit's unsent text replaced the older draft it
  had only named, and the person who had not copied from it lost it. So both
  stay; the one kept against the server's text now is offered, and every
  other (`olderDrafts`, newest first, a pre-base name among them) is named
  under the scissors. `e` on a failed edit makes the same check
  (`reeditChecked`): it keeps the text, reads the pull request again through
  `Code.PR` -- the cached copy proves nothing after a failure, which may be
  the server's text having moved -- and reopens the person's text only on the
  same base; on another it opens the edit afresh through `editRequest`, the
  fresh `e`'s own builder, so the kept text is an older draft (quoted under
  the scissors instead where no draft holds it), and on a read that fails it
  opens nothing.
- **A write's outcome always lands somewhere (G-S2).** Esc on a sending
  modal records the spec in `model.detached` by gen, and a `writeDoneMsg`
  no open modal claims -- none open, or another write's -- goes to
  `lateOutcome`, which says it on the status line, keeps a failure's text as
  a draft, and on success invalidates and reloads exactly as the modal does.
  The words are held in `model.outcome`, which `describe()` answers until the
  next key: every landing re-describes the screen, so a status set once is
  gone before anyone reads it.
- **An error is never only one cut line (G-S3).** The modal is a title, a
  body that wraps and scrolls, and a footer that does neither, its body cut to
  what `modalBodyRoom` says the frame can spare -- a modal as tall as its text
  used to push the status bar off the bottom. A failed read's row carries its
  error (`errorView`), and a list or an Overview widget wraps that row into the
  rows it does not fill, never into rows the cursor or the scroll arithmetic
  counts, so wrapping cannot hide a row. `errorOnShow` is the one answer to
  "which error is a person looking at" -- a failed modal, a late write's
  status, the row under the cursor, an Overview panel, the banner -- and it is
  what `y` copies and what `!` opens, falling back to `lastErr`. The status
  row's `! error` key follows it too, except for the row under the cursor
  (`errorShown(false)`): that row is the error. The hint leads the KEYS, not
  the status text, because the row cuts the keys first: in the status text it
  took the breadcrumb's room and cut "› Needs you" at 60 columns (the pty walk
  found it). Two statuses still say it in words, a late failure's "— press !
  to see it" and a kept list's "— ! for why", and the key stands down for
  them only while the fitted row shows those words (`bangWordsIn`): at 80
  columns a late failure's reason cut them, and the row offered no `!` at
  all (P6-E). When the status is what the row cuts, `! error` is kept with
  `? help`, since the cut is what `!` undoes. The Overview is in that list because its
  reads never raise the banner.
- **The status row's keys are hints, each shown whole or not at all (G-S5).**
  They were a fixed string per kind of screen, cut by `padTo` wherever the
  row ended (`j/`, `0 men`), with no `?`, no write key, and the list's keys
  under a modal that was taking every keystroke. `statusKeys` now answers a
  list of `keyHint`s in drawing order, each with a `keep`, and `fitStatusRow`
  gives the row away in one order: the breadcrumb down to its last screen
  (`crumbFloor`), then hints by keep, then `! error`, then the rest of the
  crumb, then the status, cut with "…"; a `keepAlways` hint -- `? help`, a
  modal's way out -- goes last. A screen names its main writes in
  `Screen.writes`, filtered by `hostCannot` and `--read-only` when drawn, so
  the footer is a declaration the screen makes, not a list of screen names
  here. Under a modal or a prompt the crumb's floor is 0: it describes the
  screen behind, and the keys are the only way out of what is open.
- **`?` is a screen, everywhere (G-S6).** `toggleHelp` pushes
  `helpTextScreen` and `?` on it pops it, as Esc does. Filling the detail
  pane in place would have been a model-held override of what `onSelect`
  says the pane shows, and would not exist at all on the Overview or a
  board's Columns, which have no pane; a pushed screen keeps both rules and
  gets the cursor and focus back from `pop` for nothing.
- **What the code host can do, and what it calls things, is asked of it
  (G-P5).** `hostCannot` reads `forge.Capabilities` -- the verdicts, and
  `FeatureDraftEdit` -- and refuses `u`, `X` or `W` in `handleAction` before
  any modal; `hostWords` reads the optional `forge.Vocabulary` for the host's
  name (the code menu, `2` in the help), its short word for a pull request
  (`Words.PR`, "MR" on GitLab, which internal/cli's `prNoun` puts on the
  Overview's and the notifications section's rows: they read "PR #5" for a
  merge request) and its verb for `x` -- the key, and
  since P4-C the confirmation's title, headline and outcome too, through
  `writeSpec.Verb`, which only words on screen read. `wikiWord` reads the
  optional `wiki.Vocabulary` the same way, so `3` and its menu are named by
  the source that serves the wiki ("GitLab wiki", not "Confluence"). None of
  it ever compares a host's name, for amendment A1's reason.
- **A time is said one way, in every pane (P6-E).** `when` (detailstyle.go)
  says a moment: `formatAge`'s age within `recentWindow`, a week, and the
  local date (`dateLayout`) before it or ahead of the clock; `formatAge`
  itself is the status row's, the frames' and the Overview's age, and counts
  days past a day. Every moment the TUI words itself goes through it -- a
  detail's Updated, comment and thread heads, the comments list, the issue
  list's `updated` column, Needs you, a build's start -- because there were
  three shapes for one kind of fact ("2026-11-28", "5d ago", "167h ago") and
  nothing on screen could be compared with what sat beside it. A sprint's end
  is a deadline, so it is the date always. What a pane shows as a command's
  own text -- History, Activity, a build's detail -- keeps that command's
  stamps: rewording them would make the pane a second formatter of the
  command's lines.
- **A row laid out in columns says where its last column starts
  (`markup.Row.Hang`), and wraps under it (P6-E).** `wrapText` carries a
  line's leading indent onto its continuations and re-flows the rest, which
  is right for prose and wrong for a row whose padding IS the layout:
  "Branch   walk/oak-parser →" became "Branch walk/oak-parser →" over "main"
  at column zero, a check's description wrapped under its state, and the
  help's "y copy the row's antler command" lost its column at 80. A row
  built in columns -- `fieldRows`, reviewers, checks, Related, a help key row
  (`helpRowHang`, the help's own key-row mark) -- sets `Hang`, and
  `wrapHanging` keeps the head as written and flows the rest in the room
  right of it. The field is on `pkg/markup.Row` because it is how a pane
  draws a row, which is what that type is for; every converter leaves it 0,
  and `tracker.Doc` marshals its text alone, so no `--json` moves. A row
  whose hang leaves under `minHangRoom` cells wraps from its own indent as
  before.
- **The overview of a pull request's own screen reads what a reviewer opens
  it for (G-P4)** -- its CI checks and the server's merge check -- and the
  list's pane does not: resting on a list row asks nothing (prSeeds), and
  two reads per row passed over would be the spend seeding removed.
  `prOverview` asks both when the screen is opened, as quiet loads, so a
  failure costs its own line and never the banner. Neither read is written
  here: the checks are `Options.PRChecks`, internal/cli's `readPRChecks`
  handed over (the host's pull-request reading, else the head commit's, else
  the refusal by the source's name), and the merge check is the adapter's
  own `PR(..., withMergeCheck true)`, asked only for an open pull request.
  A write that changes its standing drops the merge key with the pull
  request. The description goes through `markup.MarkdownToLines`, the
  converter a Markdown tracker's issue description goes through: every code
  host an adapter here serves stores a description as Markdown.
- **What an adapter notes about a write is said, not dropped.** `antler`
  prints a `forge.WriteNoter`'s notes on stderr (Bitbucket's slug fallback);
  the TUI has no stderr under the alt screen, so `takeNotes` asks the same
  seam after the preview and after the send, from inside the one execute
  call site, and the notes ride on the preview text, on `writeDoneMsg` into
  the result, or into the error (`withNotes`, wrapped so `errors.Is` still
  sees through it). No second slug lookup: the adapter's words, carried.
- **A load that has gone out and not landed is `inflight`, and is not asked
  for twice.** A tab is fetched when it is first shown, and `R` and the refetch
  tick fetch every shown tab together (`shownSectionLoads`), so walking
  through the tabs while such a burst is still arriving would otherwise send
  each request again, once per tab visited.
  `reload` and `shownSectionLoads` both skip a key that is marked, and a
  `loadedMsg` clears the mark whatever it carries -- **including while the
  modal is open and swallows it**, because a key left marked is never asked
  for again, not even by `r`: every tab whose fetch landed behind a quickly
  opened modal would read `…` for the rest of the session.
- **A list row is CELLS, and the screen declares the columns.** It was one
  preformatted `Label` per row, built with each screen's own `fmt.Sprintf`
  arithmetic, so no two screens could share a column and none could be hidden
  or widened. `internal/tui/columns.go` is the one renderer: a `column` is a
  name, a width, a `MinWidth` and a `hidden`, a width of **zero** means "as
  wide as the widest cell in this list", and the LAST visible column takes the
  room that is left. **`MinWidth` is a floor on that automatic path, not a
  second width** — it reads only when `Width` is left at zero — and what it
  floors is the one thing automatic sizing would otherwise get wrong: a list
  of short cells still lines up at the floor, same as a fixed `Width` would,
  but a list with one over-long cell GROWS the column past it instead of
  truncating with `render.Fit`'s ellipsis. That is for the one kind of cell a
  reader cannot afford cut — an identifier retyped into `antler issue <KEY>`,
  `antler pr <id>`, `antler cql 'space=...'` or a browser — where the hand-rolled
  `%-Ns` row this replaced overflowed instead and stayed readable, so cutting
  it would be a regression a fixed-width column never had. Every identifier
  column declares one for that reason. **The floor is a promise about
  RESOLUTION and not about the frame**, which is the half worth knowing before
  declaring the next one: `renderCells` still clamps any column to the room
  the pane has left (`w = width - used`) and fits the cell to that, so a pane
  too narrow for the grown column cuts the identifier anyway. Every identifier
  column shares that ceiling. Writing the rail down as "always grows, never
  cuts" would be stronger than the code, which is the kind of claim this
  paragraph exists to stop rather than to make. The distinction it rests on
  is the one `padTo` already spelled out:
  **`render.Fit` per cell**, because the ellipsis is what tells a reader the
  text continues, and **`padTo` to fill a cell and once more in `View` for the
  frame**, because a frame wants an exact width and no punctuation it did not
  ask for. Giving them the same job is how one gets used where the other was
  meant. Every cell is tab-expanded before anything counts it — a tab is one
  rune and four cells, which is a defect the frame harness has already caught
  once — and every count is runes. A row with **one** cell is rendered
  verbatim: that is a placeholder, an error, or a screen that has not been
  migrated, which is what let this land one screen at a time. `threadRows` is
  deliberately not a table, for the reason its own comment gives.
  **The renderer takes cells, never a `listRow`** — `cellsOf` is the adapter —
  for the same reason `clampScroll` takes four ints rather than a `*listPane`:
  a layout function that can only be called by building a pane cannot be
  graded without one, and everything in `layout.go` is already this shape.
- **A screen returns a message, never a mutation.** `onEnter`, `onCycle` and
  `onAction` run while the model is a value being updated, so they return
  `pushMsg`, `replaceMsg`, `statusMsg`, `needsTextMsg` or `beginWriteMsg`.
  This is the same rule as "no closure may capture `*model`", applied to the
  return value rather than to the capture.
- **`onSelect` says what the detail pane should show and what fetch that
  still needs; the model puts it there.** That is what keeps every renderer a
  pure function of a cache entry and a width, which is the only reason the
  detail panes are testable without a terminal. A renderer that produces
  spans wraps its own lines and sets `Prewrapped`, because re-wrapping would
  leave every span pointing at rows it does not own -- a reply aimed at the
  wrong comment.
- **A list's answer fills its rows' details, so resting on a pull-request
  row asks nothing.** Every forge adapter decodes a listing's item and a
  single pull request with one function, and the overview asks for no merge
  check -- the only thing the single read adds -- so `prSeeds` files each
  listed pull request under its own `prKey` through `loadedMsg.seed`, which
  the model files on the main loop beside the list. That was one request per
  row, the largest single spend of a host's budget in the browser. The PR
  list, a dashboard code section and the branch list's annotation all seed;
  `r` on a list re-seeds every row it carries. An issue row is NOT seeded:
  the search asks six fields and the detail eighteen, and an issue rendered
  from the six would be a wrong answer that looks complete.
- **An issue row's detail is ONE request where the tracker can say both
  halves in one.** `tracker.IssueWithCommentsReader` is optional and asked
  for by type assertion: Jira Data Center embeds the comment page in the
  issue's own response when asked for the field -- measured 2026-09-25 as a
  page of up to 1000, `total` matching on all thirty issues checked -- so
  `jirav2.IssueWithComments` asks the eighteen fields plus `comment`, and
  Data Center alone declares `tracker.FeatureIssueWithComments`: the method
  exists on Cloud too, which is unmeasured, and there the TUI keeps its two
  requests -- so a comments failure costs the comments rather than the
  description, which gluing two requests into one error would. In the TUI the issue key is the read's own and the comments
  are its seed, so a failed read never asks for the comments alone.
  `TestEveryJiraContractOffersTheOneRequestIssueDetail` walks the contract
  table, because a constructor that wrapped the adapter would fail the
  assertion silently and halve nothing.
- **The detail fetch is debounced by 150ms**, the Python TUI's own figure.
  Without it, scrolling a fifty-row list issues fifty requests for
  forty-nine details nobody looked at. A settle carries the generation it was
  started for, so a tick for a row already moved off lands nowhere --
  otherwise the debounce would delay the requests rather than prevent them.
  **A hidden detail pane (`p`, #126) asks for nothing at all**:
  `selectCurrent` returns no fetch while it is hidden, and hiding it drops
  one still waiting out the debounce, so walking a list with the pane off
  costs no detail requests. Showing it again goes back through
  `selectCurrent`, which is where the skipped fetch is finally asked for.
  Hiding it also hands focus back to the list, and `Tab` will not focus it,
  for the same reason `actionContext` ignores a range left behind by a Tab.
- **Only the DETAIL fetch is cancellable, and that asymmetry is deliberate.**
  `onSelect` hands back a `detailFetch` -- reads that have not started, each
  taking a `context.Context` -- which the model mints at the SETTLE and cancels
  when the cursor leaves the row. A `Screen`'s own `load` is never cancelled,
  because cancelling it can INCREASE total requests: a user who drills in,
  backs out and re-enters would refetch from an empty cache, where a load left
  to finish warms it. The closure closes over the ctx value and never over
  `*model`, which is the same rail as everywhere else here.

  **And the cancel reaches only a request still QUEUED.** `pkg/transport`
  builds the request on `context.WithoutCancel(ctx)`, so only the wait for a
  slot or a token honours the cancel; a request already sent runs to
  completion and its answer lands in the cache
  (`TestARequestCancelledAfterItWasSentStillReturnsItsAnswer`). Cancelling a
  sent request saves nothing -- the server does the work regardless and the
  budget is spent -- and abandoning its answer made a cursor that came back to
  the row pay twice. Under a rate budget, queueing is where most waiting
  happens, so this is where the cancel still earns its keep.
- **"When the cursor leaves the row" is checked, not assumed, and the check is
  the list key plus the row index.** `selectCurrent` runs from `reload` as well
  as from a key, and `reload` runs on every result that lands -- so a cancel on
  every call would kill a fetch nobody walked away from. On an issue row that
  COSTS a request instead of saving one: `issueDetail` asks for the issue and
  its comments under one context, so the first to land would cancel its own
  sibling and re-arm it, three requests where there are two. The pull-request
  and branch lists amplify it, their loads batching an identity lookup whose
  result lands as an unrelated message. The identity is the key and the index
  rather than the row payload, because `payload any` is not guaranteed
  comparable and `==` on one holding a slice panics; `selectFor` and
  `selectCancel` are written together and only together, so they cannot come to
  describe different rows.
- **A detail fetch is KEYED, and a key already in flight is never asked for
  again.** `onSelect` returns a `detailFetch` -- a list of `detailLoad`s, each
  a cache key and the read that fills it -- rather than one opaque closure,
  because only the model knows what is in flight. Before this, an issue row's
  two halves landed separately, the first reload re-armed the debounce for the
  half still out, and the settle cancelled that request -- already sent,
  already paid for -- and sent it again: one row the cursor never left cost
  four requests in `TestARowsDetailIsAskedForOncePerKeyWhateverLandsMeanwhile`
  (the test that replaced the one pinning the double fetch as intended). A
  settle on the SAME row now reuses its context; only a settle on a new row
  cancels the old one.
- **A `context.Canceled` result is dropped WHOLE: not cached, not on `m.err`,
  and no reload -- but it re-selects.** A read still queued when the cursor
  left is cancelled, and the cursor can be back before the cancellation lands,
  find the key in flight and ask for nothing; the landing is the one moment
  that can notice (`TestReturningToARowBeforeItsCancelledReadLandsStillFetchesIt`).
  Caching one poisons the key the user is walking back to, because `reload`
  refetches on a miss and a cached error is a hit. Re-selecting rather than
  reloading is not the loop it would once have been -- a cancellation
  reloading, the reload cancelling the fetch that replaced it, round again --
  because `selectCurrent` now cancels only when the cursor has moved, and
  never re-sends a key already in flight. Underneath it, `pkg/transport`'s `attempt` answers
  `ctx.Err()` rather than `ErrUnreachable` when the context is done -- for a
  queued wait, and for a sent request whose connection then fails -- or every
  one of these rules fires on the wrong error and the screen says the VPN is
  down every time a cursor moves.
- **A 429 is cached like any other error and then asked for again, twice.**
  So is a 403 carrying `Retry-After`: the TUI asks `transport.Throttled`,
  which answers yes for both, rather than reading a status itself.
  Leaving it uncached spins, for the reason the `loadedMsg` comment already
  gives; leaving it terminal makes the one status meaning "ask again shortly"
  read as a 404. So one `tea.Tick` for the host's own delay drops the key and
  reloads, at most twice per key before the status bar reads
  `throttled -- r to retry` -- a budget the key's own next successful load
  clears, and `r` clears the list key's budget and `R` every key's, rather
  than a lifetime cap. The tick
  carries the KEY rather than a
  generation, because the action is per key and a tick for a key whose screen
  has been left can poison nothing. The count lives on the model rather than in
  the cache entry, because the self-heal deletes that entry -- a count stored
  in it would reset itself and the self-heal would be unbounded. The tick
  honours a delay longer than `pkg/transport` would wait: that ceiling exists
  because a BLOCKING wait looks like a hang, and a tick blocks nothing. It
  touches `m.err` and `m.status` only when it is about the screen on show,
  because carrying a key rather than a generation is exactly what lets it fire
  while another screen is up. **This is the one place `internal/tui` reaches
  past `forge`/`tracker`/`wiki` and imports `pkg/transport` in production
  code**, for `transport.Throttled`: only `transport.StatusError` carries the
  `Retry-After` the self-heal needs, and normalising 429-ness into the
  abstractions would mean a new field or sentinel on three of them and every
  adapter, for one status. Deliberate, and written down here so the next reader
  finds the reason rather than the edge. `transport.HostWide` is the second
  function it reaches for, from the same import and for the same reason
  (#235): which failures are about the host or the credential rather than the
  read -- no answer, an HTML portal, a 401 -- is a `transport` fact, and the
  error banner keeps exactly those up across screens while every other
  failure belongs to the list or row that asked. `loadIssueComments` reports
  every failure as a quiet read (`landQuiet`, as a pull request's checks do):
  no banner over a description that arrived, a 429 healed, a cancellation
  dropped, and anything else kept or cached as the error. It used to cache
  any failure but those two as an empty list -- "this issue has none", with
  no error, put over the last good comments on a refresh (I2) -- and the
  detail and the issue's Comments row now draw a cached failure as a
  "Comments could not be read" section.
- **A refresh that fails keeps the last good answer (G-S9).** Every way a
  key is asked again -- `r`, `R`, the timer, a write's invalidation, an
  expiry, the 429 self-heal -- is a drop, and `drop`/`dropPrefix`/`clear`
  set the good entry aside in `cache.kept`; a read that is asked in place
  (the Overview's reports, a board) still has it in `data`. `cache.fail`
  is what a failed read now files: that answer, back on show with its own
  stamp and marked with the failure and when, or -- with nothing to keep,
  a first read -- the failure itself, as before. A miss is still a miss
  while the asking is out, so nothing reads a kept entry as an answer, and a
  read that lands forgets it. Everything that draws a value draws the kept
  one unchanged; what says it is stale is `failure`: the status line's
  `staleNote` ("; refresh failed 2m ago — ! for why"), a tab's `(2!)`, the
  detail title -- a failure mark there outranks the end of the pane's own
  title (`frameTopParts`, down to `markTitleFloor`), since an issue's
  Comments row titled "PROJ-100  2 comments" left it no room at 80 columns
  (P6-E) -- `! error` on the status row (`bangWanted` counts `staleOnShow`),
  an Overview widget's footer and header, whose "refreshed"
  is now a success's age and never a failure's. No banner rises over rows
  still worth reading; `!` opens `staleOnShow`. Two loops this would
  otherwise start are closed: the age expiry measures a marked detail from
  its `failedAt`, never its stamp (the stamp is its last success, so it
  would expire on every reload, the failure's own included), which asks it
  again once per window and lets the failure that answers start the next --
  skipped outright, as it first was, it said "refresh failed" until `r`
  (M4) -- and one a throttle refused waits for a person, as a cached 429
  does; and the timer's cursor mark is restored on a kept failure as on a
  landing.
- **A copy to the terminal goes through the frame (G-S10).** `y`, `Y` and
  `i` try pbcopy on a Mac, else wl-copy, xclip and xsel in that order,
  passing over one that fails; with none, or over SSH, the copy is an OSC 52
  sequence. That sequence is written ahead of the frame by `View` (held for
  `osc52Hold`, then let go by `osc52DoneMsg`), never written to the terminal
  from beside the renderer: a write racing the renderer's own can land
  inside an escape sequence it is drawing. It takes no cell, so the frame
  keeps its shape; the harness strips it with the other escapes. Every
  route is chosen through `clipboardEnv`, so no test runs a real program.
- **The dashboard's refetch timer is the self-heal with a different clock,
  and it must not clear `throttleTries`** (#124). `tui.refetchMinutes` is off
  unless set, and refused outside 5..1440 when `antler tui` starts (not at
  decode, so a bad value stops only the program that reads it; the ceiling is
  also what keeps minutes times `time.Minute` from overflowing into a negative
  tick, which is a spin). A `refetchTickMsg` drops the key of every SHOWN
  tab (a tab never shown has nothing cached, and asking would be the eager
  burst the lazy rule removed) and lets `reload` and `shownSectionLoads` --
  `R`'s own sweep -- ask again, so there is still one place that knows how to ask for a key. The budget is
  cleared by exactly two things, a read that landed and a person's `r`/`R`; a
  timer is neither, and clearing it on a tick hands a host that never stops
  answering 429 two fresh self-heals per tick forever.
  `TestATimedRefetchDoesNotClearTheThrottleBudget` pins it in both tab
  positions. The next tick is armed when this one is HANDLED, not when its
  reads land: a key still in flight is skipped by the same in-flight rule a tab
  visited mid-burst relies on -- and `sectionLoadFor`, the heal's path for a
  section behind another tab, now asks it too, since a heal scheduled before a
  tick can fire while the tick's refetch is out -- so a slow host costs a
  round rather than a duplicate request, and "wait for the answers" would be
  a count that a
  swallowed answer leaves wrong with the timer stopped. The modal swallows
  every other message, so the tick is let past it to re-arm and nothing else
  -- a swallowed tick ends the chain for the session. It touches `m.err` and
  `m.status` only when the section on show is being refetched, and puts that
  section's cursor back when its answer lands, because a timer nobody pressed
  must not leave the next write key aimed at another row.
- **A write key is handed an `actionContext`** -- the row, the node the pane
  is on, and the nodes a marked range covers -- because the three writes that
  need prose need different ones. The node and the range are reported only
  while the PANE is focused: a range left behind by a Tab is invisible, and a
  key acting on something the user cannot see is worse than one that does its
  usual thing.
- **`tests/fixtures/tui/` rather than `internal/tui/testdata/`** for a golden
  the boundary scanner must see: it skips any directory named `testdata`, so
  a golden there would sit outside the company-value check.
- **`NO_COLOR` drops colour and never emphasis, and the palette decides it,
  not lipgloss** (#128). lipgloss asks termenv for the environment's profile,
  and termenv answers `NO_COLOR` with `Ascii`, which discards bold, faint and
  reverse along with colour -- so every style documented as surviving
  `NO_COLOR` drew as plain text while `theme_test.go` said it was set. `Run`
  therefore gives the program its own renderer at what the terminal can DRAW
  (`terminalPalette`), and `palette.attr` withholds the foreground. A
  non-terminal and `TERM=dumb` stay `Ascii`: those are the terminal saying it
  cannot, not a person saying they would rather not. Only a real renderer shows
  this, which is why `TestNoColourDropsColourButKeepsEmphasisOnARealRenderer`
  reads escapes where the other theme tests read properties.
- **A theme restyles the vocabulary and cannot change it.** `tui.theme` is
  decoded by `pkg/config` as data and resolved by `tui.ResolveTheme`,
  which `internal/cli` calls before the program starts, like `planSections`.
  The resolved table is a copy of `styles` with existing keys overwritten, so
  `knownStyle` asks one vocabulary whatever the config says; an unknown name,
  a colour outside ANSI 0-15, and an entry that would draw as plain text are
  each refused by name.
- **`Options` is built once, for every organisation it can show.** `runTUI`
  builds the acting organisation's `Options` -- the ROOT -- and, in
  `Options.Orgs`, one entry for each other organisation the board reads:
  every one a `from` section names, and, when the board holds a
  notifications section the acting organisation can answer, every other
  organisation in `Resolution.Bound`. It happens in `internal/cli` before
  `tui.Run` and nothing changes it afterwards, because write closures rely on
  it never changing; `Orgs` is nil when the board reads the acting
  organisation alone. `internal/tui` reaches an entry only through `forOrg`,
  which is answered on the root alone: `forOrg("")` is the root and
  `forOrg(<name>)` its entry, while an entry answers only its own name and
  `""` answers false -- so a closure holding a foreign entry can never be
  handed the root in its own place (`TestForOrgIsAnsweredOnTheRootOnly`).
  Every field is one of two halves: the SESSION's (the terminal, the editor,
  the theme, the board, `ReadOnly`), taken from the root whatever the entry
  holds, or the ORGANISATION's (adapters, writers, repositories, project,
  queries, URLs). `TestEveryOptionsFieldSaysWhoseItIs` makes a new field pick
  one, and `TestForOrgTakesEachFieldFromTheSideItsScopeNames` walks every
  field both ways round. `ReadOnly` is a session field because `--read-only`
  is a promise about the person at the keyboard, not about whose row the
  cursor is on: an entry carrying its own would be one row where the flag
  stopped holding (`TestReadOnlyHoldsOnAnotherOrganisationsRow`).

  Another organisation's adapters -- and so its credential -- are reached
  only after `fromRefusal` has judged every `from` against the resolution,
  so a board in a cloned repository naming an organisation the project does
  not bind costs nothing of it
  (`TestAFromNamingAnUnboundOrganisationReadsNoCredentialOfIt`). An
  organisation a `from` names that cannot be opened refuses that section by
  title; one only a notifications section reads is a note, not a refusal.
  `orgTUIFor` builds each entry on a copy of that organisation's `Env` with
  stderr discarded, because `bbOneRepo` saying which repository it picked
  would land on the primary screen behind the alt screen (#139). Two test
  seams sit beside `tuiRun`, nil outside a test like it: `tuiAdapters(org)`
  takes the organisation the asking `Env` acts for, so a test can give two
  organisations two declarations and see which one a section was planned
  against; `tuiNotify` replaces the one call building the notifications
  reader, because that reader is a closure and what `runTUI` handed it --
  the organisations it opened, the notes for those it could not -- is
  invisible in the `Options` it returns
  (`TestRunTUIHandsTheNotificationsReaderTheOrganisationsItOpened`).
- **A key, a screen and a write name their organisation.** Every cache key
  below the dashboard is minted by `scopedKey(org, ...)` and every
  invalidation prefix by `scopedParts`. The acting organisation's `org` is
  `""`, and its keys are byte-identical to a single-organisation session's;
  another organisation's lead with `("org", name)`, because two
  organisations' `PROJ/repo-one#823` are two pull requests
  (`TestTheSameRepositoryAndIdOnTwoOrganisationsAreTwoEntries`). A section's
  key stays `key("section", role, title)`, since titles are unique on one
  board. `meKeyFor(org)` is the viewer's login per organisation, because a
  login is never a key on its own (#45). Every `Screen` literal sets `org`
  from the `Options` that built it, and every `writeSpec` sets `Org` where it
  is built. Three `go/ast` rails hold that: `TestEveryCacheKeyIsScopedToAnOrganisation`
  (`key(` only inside `scopedKey`, `sectionKey` and `(*cache).dropPrefix`,
  package-level declarations and hand-built `cacheKey` literals included;
  every `dropPrefix` first argument a `scopedParts(...)...` or the literal
  `"section"`), `TestEveryScreenNamesItsOrganisation` and
  `TestEveryWriteSpecNamesItsOrganisation` (elided slice elements, `var` and
  `new` included); `TestTheScopeRailsActuallyBite` plants each shape. Rail 5
  is untouched, and its two tests unedited, because the organisation is
  chosen by WHICH `Options` value reaches `writerFor`/`issueWriterFor`'s one
  call site: `beginWrite` and `confirmed` resolve `forOrg(spec.Org)` first,
  and the call stays where it was. `rowOptions` -- the row's payload `Org`
  (a notifications row) else its screen's `org` -- returns `false` rather
  than the root for an organisation it holds nothing for, and every caller
  then says `noOrgOptions` and does nothing: a read answered by the wrong
  organisation names the wrong entity as surely as a write does. A
  ROWLESS action, which the keymap marks (`I`, creating an issue), takes the
  SCREEN's organisation instead -- the acting one on the notifications tab,
  the `from` one on a `from` tab -- because it is not about the row; `C`
  follows its row, whose repository and branch fill its template
  (`TestCreateIssueThroughTheKeyIgnoresTheRowsOrganisation`,
  `TestCreateIssueOnAFromTabIsThatTabsOrganisations`).
- **A row read from another organisation is that organisation's.** A `from`
  section's rows, and a notifications row from a watch on another bound
  organisation's source, are opened, seeded and written through that
  organisation's entry alone -- never refused, and never through the acting
  writer. The reason: a row carries its source the way a typed ref does,
  and `antler <write> <source>:<ref>` already reaches that host after its
  `target:` line; refusing would make every `from` section write-dead and
  the TUI the one surface where a named entity cannot be acted on. The cost:
  somebody who expected a `from` section to be read-only can write there
  after a `y`. The `target:` line names the host before that `y`, and
  `--read-only` is the switch. The line comes from `writeTargetFor`: the
  TUI's two gates are built in `internal/cli/tui_writer.go` rather than by
  `Env.gate`, so `newTUICodeWriter` and `newTUIIssueWriter` set `Target:
  e.writeTargetFor(<role>)` themselves (`writeTarget` is
  `writeTargetFor(e.writeRole)`). Bound to the entry's own `Env`, a foreign
  entry names its host and a root narrowed by `--for` names the narrowed
  organisation, while a primary acting prints nothing, so a
  single-organisation preview is byte-identical
  (`TestATUIWriteOnAnotherOrganisationsRowReachesOnlyThatHost`,
  `TestATUIWriteUnderANarrowingForNamesItsTarget`,
  `TestATUIWriteInASingleOrganisationPrintsNoTargetLine`).

  `tuiNotifications` shows a foreign row when `Orgs` holds its organisation,
  with `Org` set and its ref as the label; any other foreign row is DROPPED
  into a count note naming `antler show <ref>`, because the same path and
  id, or the same key, on the acting host is a different entity. The notes
  come in one order: that count, then `tuiOrgs`' line for each organisation
  it could not open, then whatever `notifRead` said on stderr
  (`TestANotificationsSectionShowsRowsFromAnOrganisationItCanOpen`,
  `TestTheNotificationsSectionsNotesComeInOneOrder`). A command handed over
  for a foreign row -- the write hint, the read-only hint, and `y` copying
  either -- ends in `--for <org>` (`withFor`), and is unchanged for the
  acting organisation's rows: without it, pasting `antler pr approve 823
  --repo PROJ/repo-one` from another organisation's row would approve the
  acting organisation's #823
  (`TestAHandedOverCommandForAForeignRowNamesItsOrganisation`). The one
  exception is a run `--for` narrowed away from the primary: the root's rows
  are then the narrowed organisation's while a shell in the clone acts as the
  primary, so `Options.Narrowed` (a session field, set by `runTUI` only when
  `Resolution.Org != Primary`) is named for them through `handOverFor`
  (`TestAHandedOverCommandUnderANarrowingForNamesTheNarrowedOrganisation`,
  `TestANarrowingForIsHandedToTheTUIOnlyWhenItLeavesThePrimary`). What stays
  the acting organisation's: the menus (`0`-`3`), `--issue` and `--pr` (a ref
  passed there is not routed to its organisation), the root's notifications
  reader and the theme.

### Focus belongs to the position (`mark`)

`m.focus` is one model-wide switch, so a screen's cursor was never the whole of
where you were: a `mark` that saved only the row handed Esc a list whose keys
still drove whichever pane the screen just left had focus in. `mark` therefore
carries `focus` beside `selected` and `top`, `push` saves it and `pop`
restores it, and a screen entered with Enter starts on its list (`push` sets
`focusList`, since the detail pane is reached by Tab). `replace` also resets
focus to the list, as it resets the cursor: it is a different view of the same
subject. Restoring `focusText` onto a pane `p` has hidden since the mark was
made would leave focus on a pane nobody can see, which `togglePreview` already
refuses; `pop` (and a tab switch) clamp it to the list.

### Per-tab state, and why `replace` no longer switches tabs

A tab is a browser tab: its stack, its marks, its cursor and its focus are its
own, in `tabState` (`tabs.go`). Two decisions are not obvious.

- **The active tab's history is not in `m.tabs`.** It stays in `m.stack`,
  `m.marks`, `m.list` and `m.focus`, which `push`, `pop` and `replace` already
  keep, so nothing that walks the stack had to learn that tabs exist.
  `m.tabs[m.activeTab]` is stale while its tab is on show and is written only on
  the way out; the slot being switched *to* is zeroed after it is restored, so
  there is never a second copy of a live slice that could drift from the first.
- **`replace` is not how a tab switch happens any more.** `h`/`l` used to
  `replace` the dashboard screen with the next section's (the section index
  lived on the `Screen`), which only made sense while a tab *was* a single
  screen: it threw the history away and could only run from the dashboard.
  Now the switch swaps whole histories, so it works from any depth, and
  `replace` is left for what it was for -- another view of the same subject
  (`s` on a PR list) and a menu key pressed on a menu.

A switch deliberately does not touch `throttleTries`: it is neither a landed
read nor a person pressing `r`, the only two things that give a throttled key
its budget back. It does cancel the pending detail fetch, as a cursor leaving a
row does, because that detail belonged to the tab just left.

The menus (`0`-`3`) are opened *on top of* the active tab by `openOnTab`, not
by resetting the stack, so the history a tab exists to keep is not thrown away
by a glance at a menu. A menu key pressed while a menu is on top `replace`s it
(the marks below stay), so one Esc always returns to the screen the first menu
was opened from. With no sections there are no tabs, the landing menu is the
bottom screen, and `0`/`1`-`3` keep resetting to it.

The breadcrumb (`breadcrumb.go`) is read off the stack, with the bottom
screen named as the tab bar names it (title, `@organisation`) so the two never
disagree. What gives way on a short row -- the crumb down to its last screen,
then whole keys by their keep, then the rest of the crumb, then the status --
is `fitStatusRow`'s, and docs/antler-tui.md, "The status row", says it for a
reader.

### Derived tabs

`antler tui` builds tabs the person never wrote: the project's issue list, a
tab per remembered repository, and a CI tab (`internal/cli/tui_derive.go`).
Five decisions are not obvious.

- **A derived tab is an ordinary `config.Section`, planned in `internal/cli`
  before the alt screen opens.** `internal/tui` learns one new role (`ci`) and
  two seams (`Options.CIBuilds`, `Options.CIBuild`) and nothing about
  derivation: `Options.Sections` is read by the tab bar, `tabs.go`, `forOrg`,
  the breadcrumb and most of the tests, so a wrapper type would have churned
  every one of them for nothing a `Section` cannot carry. `ValidateSections`
  keeps refusing `ci`, because `tui.sections` cannot ask for it (the public
  schema did not change); only `deriveSections` builds one, and the planning
  path (`planSectionsAs`, origin `originDerived`) lets it through unplanned,
  since `tuiCISeams` has already answered every question planning would ask.
  A derived tab is **dropped with its own note, never refused**: nobody asked
  for it by name, so a capability the organisation lacks costs the tab, and
  the note (`derivedDroppedNote`) says nothing about writing it down.
- **A section is identified by what it reads, not by its title** (`sectionKey`:
  role, `From`, title and a signature of the limit and filter blocks). Titles
  stopped being unique the moment tabs were named after what they read -- a
  hand-written `PROJ` may sit beside a derived `PROJ`, and two organisations'
  derived tabs can share a repository slug -- and a title-only key would have
  one overwrite the other's rows. The role is still the second segment, so a
  pull request write's sweep of `section/code/` still reaches exactly the code
  tabs. Two sections reading the same thing still share an entry, which is
  right. A hand-written section **never replaces a derived tab** by title; it
  is added after.
- **Order says who asked.** The Overview is first, then the derived tabs,
  then the sections the person declared. The three stand-ins (Mine, Review,
  Assigned to me) are gone with `config.DefaultSections`, so a declared list
  replaces nothing: it follows the derived tabs. `"sections": []` is the
  Overview and the derived tabs; the landing menu is the bottom screen only
  when every tab is hidden, and `tui.hide` (the Overview included) is how to
  have no tabs.
- **Another bound organisation's derived tabs come after the acting one's**,
  in `Resolution.Bound` order, labelled `@org`, and **are opened only after
  `planBoard` has accepted the declared board.** Opening an organisation reads
  its credential, so doing it first would break the guarantee that a refused
  board never reads one (`runTUI` already holds `tuiOrgs` to it for `from`
  sections). `boardOrgs` opens each organisation at most once whatever asks
  for it, so one that fails is asked for its credential once -- though on a
  board with a notifications section its failure is named twice under `?`,
  once for that section and once for its derived tabs. One that cannot be
  opened costs its derived tabs and a line under `?`.
- **A failing CI source never stops the program, even the acting
  organisation's.** Nor, now, does an issues, code or wiki source that is
  filled and cannot be opened: that role's menu says why (see "An
  organisation filling some of the roles" below). CI only adds a tab, so
  `tuiCISeams` returns a note (`orgTUI.ciNote`) instead of an error. It also derives no tab when the source cannot look builds up by
  repository (`ci.RepoBuilds`): the tab is one request per project against a
  Jenkins shared by the whole company, and falling back to one per child job
  is the multiplication the rail on rate limits forbids. Which repositories
  the tab covers, and which jobs their builds live in, is that capability's
  to answer, not `internal/cli`'s: the Jenkins adapter is handed
  `jenkins.repos` at construction (`adapterDeps`), and `Env.ciJoin` asks it
  `Join` on an adapter built without a client, so an organisation whose
  repositories have no CI link still derives no tab, says nothing, and reads
  no credential. The ci source's bases (`jenkins.folders`, or `github.repos`
  split to `[owner, repo]`; `Env.ciBases`) stay in `internal/cli`: they bound `ci
  jobs` and resolve a typed job path, which is addressing a job, not finding
  a repository's builds. Either way
  the CI tab is **dropped**, a `Dropped` "CI" entry: named "not shown" on the
  tab row, its note under "Not on this dashboard" in `?`. `tuiCISeams` runs
  while the acting organisation's options are built, so the acting CI
  source -- and its credential -- is opened before `planBoard` runs, unlike
  another organisation's.

**The issue-list slot is the one derived tab that costs requests.** On an
organisation whose tracker has boards, `tuiDerivedBoard` resolves the slot with
`jiraBoardSlotFor` -- under one deadline, after `planBoard` has accepted the
declared board and before `applyHide` -- and `deriveSections` then builds one
board tab per ranked board in place of the project's issue tab, or the issue
tab when the slot is empty. See "Jira boards" below for why the order is what
it is. Everything above this paragraph still holds for the tabs that cost
nothing; a slot that fails is the plain tab and a note, never a dropped tab.

`tui.hide` is applied last (`applyHide`), by the label the tab bar draws
(`Title`, or `Title @org`), to every tab with that label, derived or written,
and to every dropped tab with that label too, which leaves the tab row and `?`
with it. An entry naming no tab is a line under `?` rather than a refusal,
because derived titles come from the configuration and change under the
person. Such lines, and any note about no tab (no issues project, another
organisation that cannot be opened), go in `Options.BoardNotes`, **not**
`Options.Dropped`: a `Dropped` entry is named on the tab row as "not shown", and
that would announce a tab that never existed. A CI source that cannot be
opened is a tab that could not be shown, so it is a `Dropped` entry. When there
are tabs, the board notes are counted on the tab row as `+N notes (?)`, after
any "not shown", and only when it fits.

Tabs past the first are not fetched at start. `newModel` marks only tab 0
shown; `switchSection` marks the next one, and the load that `reload` owes it
is the first it has ever asked for. `R` and the timer touch only shown tabs
(`shownSectionLoads`, `refetchSections`), so a tab never visited stays `…` with
no request sent for it, and its first visit asks exactly once. This replaced
D3's eager sweep of every section at launch: "a count nobody asked for is not
a count" was true of a board of three and became a burst of requests per
start on one of a dozen tabs.

### An organisation filling some of the roles

`antler tui` once required the acting organisation to fill both the code and
the issues role and to name a repository: it was loaded strictly while every
other organisation a board reads was loaded tolerantly, so a Jira-only
organisation got `fills no "code" role`, and a GitHub one with no `repos` got
`... or pass --repo` -- which `antler tui --repo` repeated, because `--repo`
qualifies `--pr` alone (E4). Every organisation is loaded tolerantly now,
the acting one included (`tuiAdapterSet`, `tuiOrgOptions`). Four decisions
follow from that.

- **An unfilled role is a nil adapter; a filled one that cannot be opened is
  a nil adapter with a reason.** The first is a configuration without that
  role, the second a fault -- a missing credential, a contract with no
  adapter for the role, as code on Bitbucket Cloud has none -- and swallowing
  it would start a program whose every screen for that role fails on Enter
  with nothing saying why. It used to stop the program, so one source
  nothing serves cost every other role the organisation fills; now
  `tuiAdapterSet` hands the reason over as `Options.Unopened` -- the command
  line's own refusal for that source, word for word -- the role keeps its row
  on the root menu, and its menu is `unopenedScreen`: one error row saying
  why, which `!` and `y` take whole. The Overview, which used to draw nothing
  of such a role and say nothing (P4-C's ruling 22), says so in one line under
  its header (`overviewUnopened`, every organisation it reads, the wiki too),
  and `!` there opens each reason. A section reading that role, written or
  derived, is dropped with the reason (`unopenedNote`) rather than refusing
  the board, since the board is not what is wrong; `--pr` or `--issue` asking
  for it is refused with the reason. Only an organisation none of whose
  roles opened (and with no CI to show) is still refused, with the first
  reason: there is no rest to open.
- **`planSectionsAs` checks every role for being filled, not only the wiki.**
  The comment that said only the wiki needed checking leaned on runTUI having
  refused the other two first; a declared code section stating no
  capability-bearing field would otherwise pass every feature check and reach
  the program as a tab that fails on its first load.
- **An organisation filling none of `issues`, `code`, `wiki` or `ci` is
  refused** (`tuiShowsSomething`), before any adapter is built, naming the
  profile file -- a program with nothing to show is not worth a credential
  read.
- **A code host naming no repository is told what to configure, and asked
  nothing.** `tuiNoReposCommand` is `internal/cli`'s: which key reaches the
  organisation is a configuration question (the project's own settings when
  it is the primary, else the kind's section in your config). It travels as
  `Options.NoRepos`, an organisation field, and `internal/tui` only draws it:
  the code menu's first row and its pane, and a row in `My PRs`. The
  Overview's code reads are not made at all (`tuiOverviewNeeds` and
  `tuiOverviewWork` are handed no code host), since each lists repositories
  and would fail after spending a request on who "me" is; `Needs you` is not
  drawn, and a notifications section is refused by its title for the same
  reason.

The frame goldens for a Jira-only and a GitHub-no-repository organisation
follow the board corpus's pattern: `TestAnOrganisationFillingOneRoleHandsTheTUIABoard`
writes what each hands the program to `tests/fixtures/tui/boards/`, and
`TestAnOrganisationFillingOneRoleDrawsWhatItCan` draws it.

### The overview

The first tab is a `config.Section` with a role of its own, and `Options` carries
two seams per organisation to fill it. The decisions, and what each was weighed
against:

1. **The role is TUI-internal.** `roleOverview` is declared in `internal/tui`,
   not `pkg/config`, and `tui.OverviewSection()` is the only way to get the
   section. `Options.Sections` is the tab list the tab bar, `tabs.go`, `tui.hide`
   and the breadcrumb all read, so a separate field would have re-indexed every
   one of them (the CI tab's reasoning); keeping the role out of `config` means
   `ValidateSections` refuses `"overview"` as unknown, so a hand-written
   `tui.sections` cannot ask for it.
2. **Two seams, two keys per organisation.** `OverviewNeeds` is `antler log`'s
   scan and `OverviewWork` is `antler status`'s issue and pull-request reads
   plus one build-list read per mapped project. A failure inside Work is a field
   of the report, so it costs its own widget, as `antler status`'s per-section
   errors do; Needs is its own key because the scan is the costlier read and its
   failure must not blank My PRs. **Accepted cost:** an issue search and a
   pull-request listing per repository are each sent twice per organisation per
   load, once per seam. That is bounded by the scope, and `antler status` plus
   `antler log` cost the same today; one merged seam would have tied a cheap
   read's failure to the costly one's.
3. **`internal/cli` decides what "needs you" means** (`notifNeeds`), from a scan
   row and the seen marks, and the TUI only draws it: `review` is a row whose
   ball is you, `reply` a pull request you wrote with activity by someone else
   newer than your mark (it needs a feed), and
   `assigned` an issue from your worklist with no mark. A row read only because
   it is watched is never classified. The TUI has no host and no mark logic of
   its own, and the scan never marks anything seen.
4. **A pull request's CI state is one build-list read per mapped repository**,
   judged by `judgeBuilds` with a nil CI, not `prBuilds`, which spends a request
   per pull request. The read is `ci.RepoBuilds.RecentPRBuilds`, and a pull
   request's builds are picked out of it by `IsPRBuild`, judged newest-per-job and
   then worst (`judgeBuilds`), and the main-branch row's by `IsBranchBuild`, so
   the Overview never spells a job itself: Jenkins keeps a pull request's builds in
   one job, GitHub Actions in one per workflow. The words are `passed`,
   `failed`, `running`, or empty for no build of the head, a stale build or an
   unmapped repository.
7. **A widget's cursor starts on its title.** Enter on the title, a status
   heading or a note opens the widget full screen; on an item row it opens the
   item. The state (`model.ov`) lives outside the stack and `tabState`, so a pop
   or a tab switch cannot touch it and Esc returns to the widget that was
   focused, on its row.
9. **A build has its own screen** (`buildScreen`): the build as its one row with
   `ciDetail` beside it. A CI widget row and a CI tab row both open it, so Enter
   means one thing on both.
11. **The tab's count is the Needs-you count, and a failing key never raises the
   banner.** The Overview's keys land as background keys; the widget they feed
   shows the error inside itself, because one organisation's refused credential
   must not cover another's rows, and `describe()` on a landed Overview is empty,
   so a widget that drew nothing on failure would make an empty day
   indistinguishable from a broken one. The header's "refreshed" age is that of
   the oldest Overview key whose read succeeded -- a failure is not a
   refresh (G-S9) -- and with nothing but failures it reads `read failed`.

**A frame builds each widget once (M9).** The status row asks whether any
widget shows an error (`overviewErrorOnShow`, for `! error`), and it built
every widget again to find out. `overviewView` builds them once
(`overviewWidgets`) and leaves them on its own copy of the model
(`ovFrame`) while it draws the status row; outside a frame -- `!` or `y`
pressed -- the lookup builds them itself.

The Overview is for looking: no write, yank, open or search key acts on it
(`overviewForLooking`), the wheel is ignored, and it never marks anything seen.
`y` while an error is on show is the one exception: it copies the error, as
everywhere (P4-B ruling), because copying an error is not acting on a
glimpsed row, and refused, a late write's failure there could be copied only
by opening it with `!` first.

### Jira boards

The issue-list slot's boards, and the two views of a board (`internal/tui`'s
`jira_board*.go`, `internal/cli/tui_boards.go`). The decisions that are not
obvious, with what each was weighed against.

- **The slot is resolved in `internal/cli`, before the alt screen opens, under
  one deadline** (`jiraBoardSlotDeadline`, five seconds, shared by every
  organisation the project binds and by the opening of the organisations
  themselves). `tui.hide` names a board by its server name, so the names must
  be known when `applyHide` runs; resolving lazily in the TUI would have
  made a hide a lie for a tab that appeared afterwards. The accepted cost is a
  start-up that waits, at most five seconds, on a Jira that is down: one
  request for the project's boards, one per located board (at most
  `jiraBoardsChecked`, ten), and then nothing. A server that is down, slow or
  refusing costs the slot (the plain issue tab and a note under `?`), never the
  program, and nothing goes to stderr because the alt screen is not yet open
  (#139). A deadline that passes mid-ranking falls back whole, since the boards
  it never reached might have outranked the ones it did; a failure that leaves
  some boards ranked keeps them and says so. It runs after `planBoard`, so a
  refused board spends no board request.
  A slot that fails with a `tui.hide` naming one of the boards it would have
  made leaves that entry naming no tab, and so the usual hide note beside the
  slot's own: two lines for what is one outage, kept because they are about
  two different things (the read, the entry) and the second is true.
- **A board's id travels in `config.Section.JiraBoard`, tagged `json:"-"`.**
  `ValidateSections` never sees it and the decoder refuses the key, so
  `tui.sections` cannot ask for a board -- the Overview's reasoning, since a
  board id is not something a person's file may carry. `sectionSig` includes it:
  two boards with one name must not share a cache entry. The role is declared in
  `internal/tui` (`RoleJiraBoard`) and exported only so `internal/cli` can
  recognise a board tab it derived, never to mint one; `tui.JiraBoardSection`
  does that.
- **One cursor, two views.** A board's rows are, per column, a heading and then
  its cards (or one row saying the column is empty). The Columns view maps
  `m.list.Selected` to a (column, card) and back, so `o`, `Y`, `i`, `/` and
  the card's detail work unchanged, and a switch of view, a refresh or a
  resize across the fit threshold keeps the same card selected: the cursor is
  restored by what it rested on (the issue key), never by a row index.
- **Fold state and the per-board view choice live in `model.jb`,** outside the
  navigation stack and `tabState`, keyed by organisation and board id. The
  model applies folding to the rows, so no screen closure captures `*model`
  (the TUI rail), and a pop or a tab switch cannot lose either.
- **The Columns view has no detail pane,** so it fetches no detail. Enter
  opens the card's issue screen, whose description carries the pull request
  block and reads that pull request's CI (`Options.PRCI`). In the List the
  detail pane does the same for the selected card. That one read is the
  only place a board costs a CI request, and a failed one costs only the CI
  word (`landQuiet`), not the banner: a board of fifty cards must not be fifty
  CI reads, and a CI server's fault must not mark a board as broken.
- **A chosen Columns view that no longer fits is drawn as the List,** with the
  choice kept (`columns need <n> cells -- showing the list`); an unchosen view
  follows the fit rule at every draw. Dropping the choice would have made a
  resize through the threshold forget what the person asked for.
- **A screen may have one header row** (`Screen.header`) between the tab row
  and the panes: a board's name, sprint and what narrows it, in both views.
  It is one row, taken from `listHeight`, so every frame stays the terminal's
  size.
- **A card's pull request is, among those naming its key, an open one before
  any other, and among equals the newest:** the higher id within one
  repository, the later `Updated` across repositories (each counts its own
  ids), the others counted as `+n` (`cli.newerLink`). A failing pull request listing
  links nothing, since a partial list could let a merged pull request stand in
  for an open one in the repository that failed.
- **A board never reads what it can take from the cache,** and cached boards
  are dropped by any write elsewhere: a card's linked pull request or its
  status is exactly what a write changes.

**The per-load cost** is the board's configuration, its sprint, its issues
(each read once, a card read capped at 200) and one pull request listing per
remembered repository to link them. `f` is client-side and costs nothing; `F`
reads the board again under a filter. Jira Data Center serves no quick filters
(measured, 2026-11-12), so `tracker.ErrNoQuickFilters` is answered before any
request and the TUI is handed no quick-filter seam for that adapter: no hint,
no picker, and `F` says so.

### The frame look

Every pane is drawn by `framedPane` (`frame.go`) into exactly the rows and
cells it was given, title set into the top edge. The decisions worth keeping:

- **Focus is a style slot, and in mono a line weight.** The focused pane's
  frame and title use the `accent` slot and the other `frame` (faint), whose
  rows are faded by dimming each row's own colour rather than replacing it, so
  a priority tint survives the fade. Without colour there is no hue to say
  which pane has focus, so the focused frame is heavy (`ThickBorder`) -- which
  is also the only way a golden, rendered with its styling stripped, can pin
  focus.
- **The selected row is a bar, `▌` focused and `▏` unfocused,** two glyphs
  rather than one in two styles because mono has no styles to tell them
  apart. The row keeps its own style instead of going reverse.
- **Below `framedMinWidth` (80 columns, the TERMINAL's width, not the pane's)
  a pane keeps only its title edge.** A pane-width rule would strip the
  borders from both halves of a 100-column terminal. `listHeight` subtracts
  `frameRows()`; one that forgot it would push the status row off the bottom,
  as an uncounted tab row once did.
- **Edges are measured with `render.Width`, never lipgloss's own width
  handling,** and a styled body row is cut and padded by `fitStyled`, not
  `padTo`, which would turn every escape into U+FFFD.

### How a detail stays fresh

A detail (an issue's description and comments, a pull request's comments) is
cached under its own key and fetched only on a miss, so it can be hours older
than the list beside it. Two rules, in `freshness.go`; no TTL for lists.

1. **A landing list drops what it says changed.** When a list lands, a row
   whose server `updated` is later than when its detail was stored has that
   detail dropped (`dropStaleDetails`, run before the list's own put and its
   seeds, so a PR overview the list reseeds is not dropped). The next selection
   takes the ordinary miss path. A key in flight is spared, since its answer is
   newer than whatever would drop it, and a detail key is scoped by the row's
   organisation so another organisation's `PROJ-100` is never dropped for the
   acting one's. A row with no readable `updated` keeps what it has.
2. **A pull request's detail also expires by age,** on selection. Every
   builder of that detail is `prDetail` (`screens_bitbucket.go`), which sets
   `detail.expires`; it serves a repository's PR list, a dashboard code
   section, a notifications PR row and the Overview row of a PR's own menu.
   The Comments, Diff and Activity screens use other builders, and the
   Branches screen draws no pull-request detail; none is age-expired. A PR
   overview and comments older than `detailExpiry()` -- `tui.refetchMinutes`
   when set, else five minutes, floored at one minute -- are dropped and
   re-asked by the same miss path (debounce, in-flight check, cancel). The
   floor exists because an interval shorter than a read would find what it just
   fetched already stale and loop. A cached error is not expired: it is an
   answer, not an aged detail, and a 429 whose self-heal budget is spent would
   otherwise be re-asked every interval. A detail kept from a failed refresh
   (G-S9) expires by its failure's age instead, once per interval, and not at
   all while a throttle is what refused it. Nor does anything expire while the
   detail pane is hidden, since that path owes no fetch and a drop would buy
   nothing.

**The Overview follows both rules too.** Its running builds follow the tick:
`refetchSections` drops a landing `OverviewWork`'s running builds' details just
as it does a CI tab's, so the console of a build the Overview showed running
is re-read. The tick does **not** drop the Overview's own reports, unlike every
other list: it asks for each again through `sectionLoadFor` and the old answer
stays on show until the new one lands. Dropping put `loading...` under a
widget's full-screen list, `reload` clamped its cursor to row 0, and no
`refetchMark` could put it back, since those rows come from several keys
landing one by one -- a timer nobody pressed left the next Enter aimed at a
different row. `r` still drops them, because a person asked. A work report that lands drops the stale details of the rows it
lists like any list does (`dropStaleDetails` has an `OverviewWork` case), so a
pull request opened from a widget is not stale beside the report that says it
changed.

**Neither rule drops a screen's own list.** An issue's or a pull request's
comments key is both the detail beside its row and the Comments screen's rows.
Dropping it under that screen reloads it to its placeholder, `reload` clamps the
cursor to row 0, and the answer lands with the cursor still there -- the next
`c` replies on the wrong thread, and on a tab nobody is looking at nothing even
shows it happen. So `isScreenKey` spares any key that is some screen's `Key` on
the active stack or on any tab's saved stack; `r` on that screen still drops it,
since a person asking is the one refresh that may move the cursor.

**Why the age rule covers every code host, not only Bitbucket.** The list
carries no per-row signal for a PR overview, and Bitbucket does not bump a pull
request's `updated` for a comment or a verdict, so rule 1 is blind to exactly
what a reviewer cares about. Applying the rule only to Bitbucket would need a
host-kind branch in the TUI, which has none and must not grow one (if a host
ever needs to opt out, an optional adapter capability is the route the other
rails take; nothing here does that today).
The cost on a host that does bump `updated` is one extra request per PR per
interval, on selection only. Issue details are not age-expired: the issue
list's `updated` is trusted. The refetch timer still refetches only lists, a shown CI tab's running builds
aside (below) -- but a list re-seeds every pull request it lists, and what
was read off a pull request goes with it: its checks and merge check are a
seed's `with` (`prReadOff`), and the pull request's own read carries them
too (`loadedMsg.with`), so `putLoaded` drops them whenever it lands again
and the overview on show asks for them anew (P6-E). The timer used to leave
them, a check it saw finish still `running` beside a pull request it had
refreshed. A checks or merge read lands under its own key and re-reads no
pull request, so this is one round per list landing, never a loop, and it
leaves P6-C's once-per-window retry of a marked detail as it was.

**A running build is the one detail that goes stale on its own** (the CI tab,
`ci.go`). A build has no "updated" for rule 1 to compare, but it has the one
fact that matters, whether it is running, and the two rules read it.

- **The timer drops a shown CI tab's running builds' details** with the list,
  read off the list just before it is dropped (`dropRunningBuilds`), so following
  the tick keeps a running build's console current. Only a *shown* tab's are touched.
- **A list landing drops a detail its row contradicts** (`dropStaleDetails`
  over `[]CIBuild`): a detail cached while the build ran, beside a row that now
  says it finished (or the reverse), is dropped and re-read on selection, so a
  finished build is never shown as running. This is the one place a build
  resembles rule 1, and it is a comparison of a state, not of two timestamps.
- **A finished build's detail is kept**, with no age expiry: it cannot change,
  and an expiry would re-read a console log for nothing.
- **With the timer off, a running row says how old the list is**
  (`running · 4m ago`) because nothing will refetch it and "running" alone
  would claim a present the tab cannot vouch for. A once-a-minute tick
  (`armCIRedraw`) redraws that age from the cache **without a request**, and
  only while such a row is on show. The same chain runs while the Overview or a
  widget's full-screen list is on show, timer on or off: the header's time of
  day, its "refreshed" age and the widgets' ages are computed when the frame is
  drawn, and without the tick they would stand still until a key was pressed.

**Known limitation: clock skew.** Rule 1 compares the server's `updated` with
the local time the detail was stored. A server clock behind the local one can
make a changed row look older than its detail, so a stale detail survives until
the next change or `r`. The age rule bounds this for pull requests; for issues
it is a known gap rather than a bug the TUI can solve without a server round
trip.

`r` drops the list and the selected row's detail keys together and resets those
keys' 429 budget, because a person asked; a clock never does (rail 429), so an
expiry does not touch `throttleTries`. A detail older than a minute says so in
its frame title (`detailAgeSuffix`), reading the *youngest* of the entries it
was drawn from, since a pane is as fresh as its freshest half. An error entry
is not one of them: a failure was never fetched.

**A board view follows the same two rules, and drops nothing else.** A landing
board drops the stale details of the cards it lists (`dropStaleDetails` has a
case for it, issues and each linked pull request's comments), and nothing
age-expires, since a board draws no pull request detail of its own. The
timer refetches a *shown* board tab in place, as it does the Overview's
reports (`refetchSections`): the old answer stays on show until the new one
lands, so a Columns view does not blank and the cursor stays on its card; a
read still in flight is not asked again, and the 429 budget is left alone.
`r` and `R` are a person asking, and drop it as they drop any list. A card's CI word is never refetched by the
timer: it is re-read only when the card is selected, from a cache that a
detail read or the Overview's pull-request word filled.

### Testing a screen: the frame harness

`internal/tui/harness_test.go` is how a screen is checked. Everything else in
the package tests a function -- does this renderer produce these rows, does
this key build this spec -- which leaves the gap this file names twice: *a
renderer can be wrong on screen while its unit test passes*, because a unit
test asserts what its author believed the function does and cannot see the
frame.

The harness drives the model the way the bubbletea runtime does (a message in,
commands out, their messages back in until nothing is pending) and then looks
at the **frame**: the characters a person would see, with the styling
stripped.

```go
s := newSession(t, demoOptions(t), 80, 24)   // the size arrives as a message
s.press("2", "j", "enter")                   // keys, named as the keymap names them
s.typeIn("some query")                       // one rune at a time, as a prompt sees it
sc := s.screen()                             // []string, one per row, ANSI removed
sc.assertWellFormed(t, 80, 24)               // the shape check
sc.assertMatchesGolden(t, "prs")             // tests/fixtures/tui/screens/prs.txt
```

Three things are checkable that were not: the frame's **shape** (every row
exactly the terminal's width, exactly as many rows as it has lines, at any
size), **what is actually on it** rather than what a renderer returned, and
that it **does not change by accident**, against a golden. Regenerate the
goldens with `go test ./internal/tui/ -run TestTheScreensLookLikeThis -update`
and read the diff before accepting it.

It found two defects the whole unit suite was green through, and both are the
shape the gap predicts:

- **The frame was as tall as its content**, so the status bar floated wherever
  the list ended instead of being pinned to the last row -- and moved every
  time the list grew. Both panes are now drawn to the full height, blank rows
  included, and the frame is padded or cut to exactly the terminal's.
- **A tab is one rune and four cells.** Padding a row to the terminal's width
  counted the tab as one and lipgloss then expanded it, leaving every diff
  line and comment body containing one three cells too wide -- which wraps and
  pushes the rest of the screen down a row. `padTo` expands tabs before it
  counts, which moves the decision rather than changing it.

`TestTheFrameCheckActuallyBites` plants each defect and requires the check to
report it, for the same reason `TestTheBoundaryScannerActuallyBites` exists: an
assertion nobody has watched fail might be checking nothing.

**`assertStatusBarLast` is the check the shape cannot make**, and
`assertFrame` runs the two together. A row drawn that the layout arithmetic
did not count -- the dashboard's tab row, before #122 fixed `listHeight` --
leaves the frame exactly the right shape, because `View` cuts it to the
terminal's height; what is lost is the BOTTOM row, the status bar, where every
hint and every refusal is said. So it requires the last row to be the model's
own `statusRow` rather than looking for `q quit`, which a long status line
would push off and a list row mentioning quitting would match.
`TestTheFrameCheckActuallyBites` plants that defect too, against this check,
since the shape check passes it by design.

**A board reaches the harness through a corpus, not a hook.** That two
project roots draw two boards is a claim spanning both packages: which
sections and organisations a root hands over is `internal/cli`'s, and how
they draw is `internal/tui`'s -- which cannot import `internal/cli`, and
whose harness is test-only. So `TestExitTwoProjectRootsHandTheTUITwoBoards`
runs `antler tui`'s real body from each root, through the seams above, and
writes what it handed over -- the sections and the sorted names in `Orgs` --
to `tests/fixtures/tui/boards/<root>.json`; and
`TestExitTwoProjectRootsDrawTwoBoards` reads those files and draws each
through the harness against `screens/board-<root>.txt`. The corpus is the
join both halves grade, so neither passes on its own. An exported "render a
frame" function would have been the shorter path and is the wrong one: it
is production API whose only caller is a test. Regenerate the internal/cli
half with `-update` first, then the internal/tui one, and read both diffs.

**What it still cannot see** is a real terminal -- escape sequences, the alt
screen, a resize arriving mid-frame, and how an emulator interprets what it is
handed. The walk in a real terminal stays an obligation. This narrows what it
has to catch; it does not replace it.

Two bubbletea traps are worth knowing before adding a screen, because both
produce a TUI that looks wired and does nothing:

- **`Init()` has a value receiver.** A `push` performed inside it mutates a
  copy and is discarded, leaving no screens and no explanation. `newModel` is
  the last place that can mutate the model and have it survive.
- **No closure may capture `*model`.** bubbletea passes the model by value
  through every `Update`, so a screen or write closure holding a `*model` holds
  the address of whichever copy built it -- live for one message and stale
  after. Screens close over the **cache pointer**; write closures close over
  **`Options`**, which never changes.


## Reasoning moved out of the user guide

`docs/antler-tui.md` says what the browser does; the reasons behind several
of its rules used to sit beside them there, and live here now.

### The menu keeps its numbers

An organisation with no wiki is offered no wiki row that fails on Enter, but
the digits do not shift to close the gap: `3` is the wiki whether or not the
organisation has one, and pressing it says the role is unfilled. A keymap
that renumbers itself per organisation is one nobody can build a habit on.

### A heading is bold, and no span is styled

A description's heading is drawn in the `heading` style, which is emphasis
with no colour on purpose: a heading is structure rather than severity, and
structure that disappears in mono makes a description unreadable rather than
merely less helpful, so it has to survive `NO_COLOR`. Every style that matters
in mono follows the same rule -- `warn` included, which is why a
High-priority row is bold as well as yellow.

The style is attached to the source line before wrapping, because a
continuation row begins with an indent, and working the style out afterwards
would mis-style every row but the first. That is the same reason the renderer
takes styles with the rows rather than deriving them.

Bold `*text*` keeps its asterisks because the pane carries one style per row.
Styling part of a line is a larger change to the renderer than the emphasis
is worth, and `pkg/markup` leaves emphasis, links and tables as their source
text for the same reason: converting them would only lose characters.

### `?` carries a dropped tab's reason

The sentence saying why a derived tab is not on the board was printed before
the terminal UI took the screen, where it landed on the scrollback and nowhere
a person could read it while the program ran. It is a line under `?` for that
reason, and the tab row names the tab so the line is findable.

### The write keys' letters

The letters follow gh-dash wherever the two tools do the same thing. Against
the Python browser's keymap that moved approve from `a` to `v`, assign from
`A` to `a`, decline from `D` to `x` and ready-for-review from `P` to `W`;
needs-work and range-select, which gh-dash has no letter for, moved out of
the way to `X` and `V`.

Two old habits now do something else. `v` then `y` -- mark a range, copy its
lines -- was harmless when both keys only copied text; `v` is approve now, so
the same two keystrokes open the confirmation and confirm it. `x` moving from
needs-work to decline is the same shape, and mitigated rather than equally
sharp: decline needs `yes` typed out, so a stray `x` cannot send it alone.

`W` sends `pr edit --ready` and never `--draft`. Turning a published pull
request back into a draft is the rarer and more surprising direction, so it
stays a deliberate command. `t` hands over `antler issue transition <KEY>`
with no target, the form that lists the moves and writes nothing: performing a
transition from the browser would first need a picker, a field form and a gate
of its own, so `t` stays a read, listed with the reads and allowed under
`--read-only`.

### Every hint names a real command

Every write key's template is a real `antler` command, in its grouped spelling
(`antler pr approve`, not the hidden flat `antler pr-approve`).
`TestEveryWriteHintNamesACommandTheBinaryHas` (`internal/cli`) walks each
template through the real command tree (`tui.ActionTemplates`), so a template
naming a command the binary does not have fails the build rather than handing
a person something that will not run.

### The pseudo-terminal walk

`dev/tui-walk.py` drives the real binary in a pseudo-terminal against a
corpus of recorded responses. A corpus keeps one directory per screen for a
reader, and `--fixtures` reads exactly one directory, so the walk flattens the
corpus into a temporary one first. `--profile` defaults to the corpus's own
`profile.json`, and the corpus's directory name picks the walk's plan: which
screens it visits, what each must show, and the one write it draws for real.

Every launch is `--read-only` but that one. It opens a comment (through
`$EDITOR`) on a pull request -- or assigns an issue, on the Jira Cloud corpus
-- and checks that the modal shows the gate's refusal (never a confirmation),
that `y` copies the error rather than sending, and that `Esc` leaves the
screen as it was. Nothing can be sent: the replay seam refuses the write at
the gate and answers every request from the recordings, and the walk refuses
to start a launch without `--read-only` that does not replay. On the three
synthetic corpora a request the corpus does not answer fails the walk (`the
corpus answers every request the crawl makes`) rather than being answered
from a neighbouring recording.

The three corpora besides the Data Center one are synthetic -- written in
each API's shape from the adapters' own wire structs, never captured from a
server -- because a capture carries real ticket text, logins and host names
(`tests/fixtures/recordings/` is gitignored for that reason). Each holds
exactly what the walk's crawl and the command-line tests over it read: a
recording nothing reads is a claim nothing checks. The Cloud corpus holds no
board recording and no one-request issue-with-comments read, since Cloud
declares neither; `antler board list` against it refuses by name before
asking anything.
