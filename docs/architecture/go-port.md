# The Go port, and what replaced the parity gate

History, not instruction. Moved out of `CLAUDE.md`; kept because "why does this command behave like this" is usually answered here.

## The parity gate, and what replaced it

**What `dev/parity.py` was, since the answer to "why does this command behave
like this" is often still it.** For the whole port, every command was graded
byte for byte against `bin/antler-py` — stdout, stderr and exit code compared
separately — and landed only when the difference was none. It finished at
**125 of 125 active cases**, with **17 retired**, each carrying its own
`retiredWhy`: three when `antler context` and roles made them structurally
uncomparable, three when the noun-verb regrouping gave a command a grouped
`--help` Python had no counterpart for, two when `antler fields` landed with no
counterpart at all, and nine where `--json` deliberately diverged to emit the
normalised `pkg/forge` and `pkg/tracker` models (`--json-raw` grades
the old contract in their place).

That gate is gone with the implementation it compared against. What replaces it
is in three parts: the frozen corpus under `tests/fixtures/`, which is now the
specification rather than a record of one (see `tests/fixtures/README.md`);
request-level `httptest` assertions wherever a write's correctness *is* the
request, because `--dry-run` grades the body a command built and not the request;
and the TUI frame harness. The thing parity could do that none of these can is
notice a change nobody described — so a behaviour change now has to be written
down to be caught, which is the cost of the deletion and worth stating plainly.

## The Go port

**Picking this up fresh: read `docs/go-port-handover.md` first.** It records what
was wrong, what nearly stayed wrong, and what is still open — including the one
thing the grading harness structurally cannot see.


**This section is history, not instruction.** The port is finished and the
Python implementation is deleted; nothing described below is a thing to do. It
is kept because "why does this command behave like this" is usually answered
here, and because a decision whose reasoning is lost gets re-litigated by
whoever meets it next.

`bin/antler` is the Go binary and is what `antler` on PATH runs. `bin/antler-py` was the
Python implementation, and for a while after the cutover it stayed installed —
the source of truth for *behaviour* and what every command was graded against —
for three reasons that bound in order: `bin/antler-tui` imported it for every read,
`dev/parity.py` compared the two, and every golden under `tests/fixtures/` was
dumped from it. Phase 5 plan 4 removed all three, in that order, and the corpus
became the specification instead — see `tests/fixtures/README.md`.

**`--json` is where "still the source of truth for behaviour" bends,
deliberately.** Everything Go diverged on before this was something Python never
had at all — `antler context`, `--for`, roles, the noun-verb grouping, `antler fields`
— so there was nothing to grade against in the first place. This is the first
time the same command, with a flag both implementations have, answers
differently on purpose. The Go binary emits a normalised model where
`bin/antler-py` emits the server's own payload, which Go still reaches through
`--json-raw`. The parity cases for `--json` are retired with that reason
recorded, and `--json-raw` cases grade the old contract in their place. This is
a documented divergence, not drift — but it does mean `bin/antler-py` is no longer
the specification for *that* flag.

It covers **three** abstractions now, on the same terms:

- the seven code-host reads (`pr`, `prs`, `branches`, `repos`, `reviewers`,
  `pr-diff`, `pr-comments`) emit `pkg/forge`'s model;
- the Jira reads (`issue`, `issue comments`, `issue attachments`, `jql`,
  `issues`, `mine`, `issue fields`, `issue transition`'s no-target listing,
  `issue link --types`) emit `pkg/tracker`'s, since the tracker
  abstraction landed;
- the wiki reads (`page`, `cql`, `spaces`) emit `pkg/wiki`'s, since the
  wiki abstraction landed. None of the three cost a parity case -- the
  seventeen retired below name no wiki command -- so unlike the other two
  groups this one has only Go-side tests standing behind it.

**The model's absences are part of that contract.** A field is a pointer when
the server's silence has to stay distinguishable from a zero: `Anchor.Line` is
nil for a comment on the FILE rather than on a line (#87 -- reading it as 0
published `path:0`, and a reply to line 0 anchors nowhere, which Bitbucket
accepts silently), `PullRequest.OpenTasks` is nil when the server did not count,
`Comment.Resolver`/`ResolvedAt` are nil on an open thread. `omitempty` then
keeps the key out of `--json` entirely, so a consumer's test for absence is a
missing key rather than a magic number.

Only two of the Jira ones cost a parity case — `issue --json` and `mine --json`
are the ones that had one — but the shape changed for all of them, which is why
the list is spelled out here rather than left as "the Jira reads too". The
Go-side tests standing behind them are `internal/cli/issue_json_test.go` and
`internal/cli/screen_json_test.go`.

`--json-raw` promises **the output as it was**, which is not the same as one
endpoint's bytes, and the seven commands split three ways on it: `pr`, `repos`
and `pr-diff` always made a single request and printed that response, so the
escape hatch hands it straight back; `reviewers`, `prs` and `branches` always
merged several (a directory lookup per candidate, a request per remembered
repo), so it reassembles the merged document in the order `bin/antler-py` built it;
`pr-comments` filters one response down to its COMMENTED activities, which is
the array Python printed. A command that never had one response to hand back
does not get to pretend it did, which is why the promise is worded as the old
output rather than as a passthrough.

The Jira reads obey the same promise and split the same way. `issue`,
`comments`, `jql`, `issues` and `mine` hand their one response straight back.
`issue fields --type`, `issue transition <KEY>`, `issue link --types` and
`issue attachments` do not: each reads an array out of an envelope (a paging
count, an `expand` string, an issue's own `fields` wrapper) that `bin/antler-py`
has never printed, so the adapter keeps the inner array as its `LastRaw` and
`--json-raw` emits that. Handing the envelope back
would be a *new* document, not the old output — which is exactly what these
three did for a while, uncaught, because only `issue fields` had a replay
fixture.

A command landed only when `dev/parity.py` found no difference — stdout, stderr
and exit code compared separately. It finished at **125 of 125 active cases**,
with **17 retired**, each carrying its own `retiredWhy`:

- **three** — `root help`, `usage error`, `whoami` — when `antler context` and roles
  made them structurally uncomparable;
- **three** — `notif help`, `pr help`, `issue help` — when the noun-verb
  regrouping gave those commands a grouped `--help` with no Python counterpart
  to grade;
- **two** — `fields export help`, `fields import help` — when `antler fields`
  landed with no `bin/antler-py` counterpart at all;
- **seven** — `pr`, `prs`, `repos`, `branches`, `reviewers`, `pr-diff --file`
  and `pr-comments`, each under `--json` — when the forge abstraction made
  `--json` the normalised model, per the divergence above;
- **two** — `issue`, `mine`, each under `--json` — when the tracker
  abstraction did the same for the Jira reads.

The first six are replaced by Go-side goldens. The two `fields` ones are covered
by their own help goldens, `tests/fixtures/help/fields-export.txt` and
`fields-import.txt`, graded by `TestEveryHelpMatchesItsGolden` like every other
command's, plus the table tests in `internal/cli/fields_test.go` for the
subcommands' own behaviour. Each of the seven `--json` ones has an active
`--json-raw` case grading the old contract in its place; all seven also have a
Go-side test grading the model end to end
(`TestJSONEmitsTheModelAndJSONRawEmitsTheServerPayload` and its
`PRs`/`Repos`/`Branches` counterparts, `TestRunPRDiffJSONEmitsTheModel`,
`TestRunPRCommentsJSONEmitsTheModel`, `TestRunReviewersJSONEmitsTheModel`). The
last of those also covers `reviewerStateWord`'s `DisplayName == ""` heuristic
(found-and-dead vs. the directory refusing to confirm a login at all) and the
per-group `Members` ordering, neither graded anywhere else. The two Jira ones
are replaced the same way: an active `--json-raw` case each, plus
`TestIssueJSONEmitsTheModelAndJSONRawEmitsTheServerPayload` and its `mine`
counterpart in `internal/cli/issue_json_test.go`.

Build it with `./dev/build-go.sh`. It used to stamp `bin/antler-py`'s
`__version__` into the binary, which is why a bare `go build` was a mistake;
the version is `internal/version.Number` now, so a bare `go build` produces the
same binary and the script is a convenience rather than a requirement. The
output is gitignored, so a fresh clone has no `antler` until that runs — `doctor.sh`
has a section that says so rather than leaving it to surface as "command not
found".

### Command groups

`antler pr approve`, `antler issue create`, `antler log watch` and `antler comment resolve`
hang off a noun (`pr`, `issue`, `log`, `comment`) rather than living at the top
level as `pr-approve` and the rest once did. The **registry stays one flat
slice**, not a tree: `registry()` in `internal/cli/root.go` returns
`[]registration` in `bin/antler-py`'s own `add_parser()` order, and a `group` field
on each entry (`""` for top level, a noun name otherwise) is what `partition()`
splits on to decide what the root gets and what each noun's own subcommand
gets. That ORDER is still load-bearing exactly the way the flat registry's was:
`newRoot` calls `root.AddCommand` in it and sets `cobra.EnableCommandSorting =
false`, so the slice IS the order the root help lists its subcommands in —
cobra sorts alphabetically otherwise. What pins it is
`tests/fixtures/help/_root.txt`, graded against the binary by
`TestEveryHelpMatchesItsGolden`. Reorder the slice and that test fails.

Every one of the 35 names the grouping retired still resolves at the top
level, and not through a cobra alias on the grouped child — `cobra.Command.Find`
searches only the *direct* children of the command it starts at, so an alias
hung on `antler pr`'s child `approve` is invisible to a lookup that starts at
`antler` itself. What actually keeps `antler pr-approve` working is a **second,
hidden top-level `cobra.Command`**, built from the same registration as
`pr approve` and named after the retired flat name. `move` is the one
exception: it was never its own flat subparser in `bin/antler-py`, only a Python
argparse alias of `issue-transition`'s parser, so it is registered as a
genuine cobra alias on `issue-transition`'s own hidden twin rather than getting
a twin of its own. Cobra builds a usage line from the command it resolved to
rather than from the word that was typed, so `antler move --help` says `antler
issue-transition`; a twin would say `antler move` and would be a second command
object for one behaviour. `TestMoveUsageEchoesTransition` pins it.
`internal/cli/group_test.go`'s `TestEveryRetiredNameStillResolves` drives this
from the same 35-entry list, asserted at that length, so deleting one fails the
build rather than silently shrinking the check.

### The write path goes through the adapter

Since P2a, the Bitbucket **writes** run through `pkg/forge`, not through
`internal/cli`'s own request building. The shape is worth knowing before
touching one:

- **`forge.Sender` is the seam.** `pkg/forge` declares it; `internal/cli`'s
  `gateSender` implements it over `write.Call`. The adapter decides what
  requests a write is made of and every one arrives at the gate, so `write.Call`
  is still the single mutation funnel and the `--dry-run` line still has the
  exact shape `dev/parity.py` diffs. `Send` returns `(resp, sent, err)`: `sent`
  is false when `--dry-run` printed the request and sent nothing, which neither
  of the other two returns can say — an error would make a preview look like a
  failure, and a nil body is also what a 204 returns.
- **Rail 11 lives in `bitbucketv1.Adapter.EditPR`**, which reads the version and
  re-sends the reviewers. A nil field on `EditIntent` means "leave alone", which
  is what lets the adapter tell "no new reviewers" from "no reviewers".
  `TestARetitleReSendsEveryReviewer` (`internal/cli/write_pr_edit_test.go`) is
  its own request-level test, on the same `httptest` shape three more of the
  ten code-host writes now share: `TestMergeSendsTheVersionItRead`
  (`internal/cli/write_pr_merge_test.go`) reads the version twice off the wire,
  in the query and the body; `TestCreatePostsTitleBranchesAndReviewers`
  (`internal/cli/write_pr_create_test.go`) reads the title, both refs and the
  reviewers off the POST; `TestCommentWithALineAnchorPostsTheAnchorRail12Built`
  (`internal/cli/write_pr_comment_test.go`) is rail 12 below, end to end. All
  four use `write_harness_test.go`'s `newWriteHarness`, which `newPREditHarness`
  is now a thin wrapper over.
- **Rail 12 lives in `bitbucketv1.Adapter.PrepareAnchor`** (`pkg/forge/bitbucketv1/anchor.go`,
  moved wholesale from `internal/cli`, golden table and all). It is a *separate*
  call from `CommentPR`, made before the confirmation prompt: a refusal has to
  come before the user is asked, which is also the output order that is graded.
  It returns a `forge.PreparedAnchor` whose payload is unexported — a caller
  that could read it could build one — and the three refusals come back as typed
  errors (`FileNotInDiffError`, `LineNotAnchorableError`,
  `RangeNotAnchorableError`) that `explainAnchorRefusal` renders, because which
  lines are anchorable is a dialogue with a person and the adapter should know
  nothing about a terminal.
- **All ten code-host writes go through it**, and the pre-forge `bbWrite` helper
  is gone rather than left beside it: two ways to write is how one of them stops
  being the one with the rails. `pr create`'s three lookups -- the default
  branch, reviewer groups and default reviewers -- are optional interfaces
  beside `forge.Code` (`DefaultBranchReader`, `ReviewerGroupReader`,
  `DefaultReviewersReader`), asked for by type assertion (#89): Bitbucket has
  all three, GitLab and GitHub only the first, so `--reviewer-group` is refused
  by name there and default reviewers contribute nothing. They used to be
  Bitbucket requests made through Bitbucket's own client, which is why the
  command refused every other code host before asking anything.
- **`forge.Code.Comment` reads one comment, and reports the node's OWN state**,
  where `Comments` reports its thread's. Both readings are right for their
  caller: a listing should show a node in a resolved thread as resolved, while
  `comment unresolve` on that node has something to do and must not be refused
  as "already OPEN". `TestOneCommentReportsItsOwnStateNotItsThreads` pins both
  from the same bytes.
- **`--json` on a write emits the model; `--json-raw` emits the server's own
  payload**, the same split P1 made for the seven code-host reads. Only the
  sender ever sees that payload, which is why `gateSender` keeps the last one.

**GitLab writes too, since P2b, and its rails are not Bitbucket's.** Both
adapters satisfy the same interface; what differs is what each server does with
a mistake, and that was measured rather than read (spec D4):

- **There is no rail 11 on GitLab.** Its `PUT` is a patch: omitting
  `reviewer_ids` leaves the reviewers alone. So a nil `EditIntent.Reviewers`
  must send *nothing* there, where the Bitbucket adapter carries the current
  list forward. Sending `[]` would clear them — rail 11's mistake arrived at
  from the other direction.
- **Rail 12 applies to ranges only.** GitLab validates a single-line position
  server-side and answers 400 when it cannot build a `line_code` — including
  when the fields are wrong for the line's kind (added takes `new_line` alone,
  removed `old_line` alone, unchanged both). But a range's
  `line_range.line_code` is stored verbatim, wrong or right. That is the one
  place a GitLab comment lands nowhere, so the adapter computes it from the
  diff model's own numbers: `SHA1(new path)_<source>_<destination>`, where an
  added line's source is the next *unconsumed* line — the convention
  `forge.Line` already carries, confirmed against five notes written through
  GitLab's own web UI.
- **A draft is a title prefix**, not a field, so flipping it sends a title.
  **Reviewers are numeric ids**, so logins are resolved first; a login the
  directory will not confirm is dropped rather than failing the whole edit.
  **`needs-work` does not exist** and is refused by name.
- **`comment resolve` resolves the DISCUSSION**, not the note, and nothing maps
  a note id back to its discussion — so it is a listing walk.

**One thing the cutover did not buy, and it matters:** the write paths are
graded by `--dry-run`, a request assertion against an `httptest` server, or a
refusal — and a request assertion cannot see a response. Some have since been
run live: seven GitLab issue writes, two Atlassian Cloud writes, and GitHub's
anchor, which was measured by posting real review comments.

**Every Bitbucket and Jira Data Center write is still unexercised**, and those
are the ones `antler` runs most. That was deliberate — these hosts are shared — but
it leaves the response-handling half of each of them untested against a real
reply. Tracked as #78, which carries the order to do them in; do not read the
green suite as evidence the debt is cleared.

Two seams exist only for this, and neither is a feature for end users.
`$ANTLER_HTTP_REPLAY=<dir>` serves reads from recorded responses;
`$ANTLER_HTTP_RECORD=<dir>` writes them. Every mutating command refuses outright
while either is set, and setting both at once is refused. They were
`bin/antler-py`'s first and are `pkg/transport`'s now, as `Options.Replay` and
`Options.Record`: the transport reads no environment, and `internal/cli`'s
`cliOptions` reads the two variables when it builds a client. `antler tui
--fixtures` sets the replay one rather than selecting a second implementation,
which is what makes the TUI's fixture mode one client instead of two.

A recording holds real ticket text and logins, so `tests/fixtures/recordings/`
is gitignored — and it is **absent**, because recording needs the VPN and the
real servers. `dev/mkfixture.py` rebuilt a synthetic fixture from one and is
deleted with the rest, so the committed corpus under `tests/fixtures/replay/`
can no longer be regenerated. `tests/test_fixture_corpus.py` used to fail the
build if anything real reached it; that check is gone, and what covers it now is
`TestNoCompanySpecificValueInGoSource` — for profile-derived terms, not for real
logins. See commit `bb0eba9`.

That corpus check now also fails if a recorded request is **unreachable**.
Replay is keyed on the request, and the request is the filename, so when one
command makes two calls and the second is addressed by an id read out of the
first response, scrambling that id in the body while leaving the filename alone
means the second recording can never be served — and nothing says so: replay
declines, both implementations take the same not-found path, and the parity case
passes while grading none of the code it names. That was true of
`tests/fixtures/replay/if-defect` for its whole life (#41). A numeric `id` is
therefore kept verbatim by the generator; an id a case types on the command line
is reachable by definition, which the check learns by reading
`dev/parity-cases.json` rather than by carrying a list of exceptions.

**A profile is configuration, never part of the binary** (#258,
`docs/superpowers/specs/2026-10-14-profiles-at-runtime-design.md`). It is one
file that declares itself, read from the user profile directory and
`$ANTLER_PROFILE_PATH`, and `antler profile import|list|show|remove` manages it;
`install.sh` seeds a checkout's `profiles/` through `profile import
--if-absent`, so validation lives in one place. `TestNoGoFileEmbedsAProfile`
keeps any `//go:embed` of one out: an embedded profile is an organisation in
every binary, which a public tree and an App Store build must not carry. The
credential side has the same shape for the same future: `transport.New` takes
`transport.SecretStore`, one method a non-desktop store implements.

**The repo carries more than one organisation, and that has a cost worth knowing.**
`profiles/` holds their profiles. Resolution's
rule 7 ("exactly one organisation") stops firing the moment a second exists, so
without a selection every command refuses as ambiguous — which is why rule 6,
`defaultOrganisation` in the **user's** config, exists. It lives there and not in
a profile on purpose: which organisation someone belongs to is a fact about them,
and a repo that shipped the answer would be picking one company as the real one.

Two consequences, both load-bearing:

- **A test that reaches a source must name its organisation, and the suite's
  default is a fixture, not a shipped one.** `internal/cli`'s `TestMain`
  installs `tests/fixtures/profiles/suite/` -- two neutral organisations,
  `house` and `house-cloud`, so "more than one" stays true of the suite --
  into its empty home, where `install.sh` puts profiles and read first, and
  sets `ANTLER_PROJECT=house` once for the package; a test whose subject *is*
  resolution clears it and says so. The goldens under
  `tests/fixtures/org-<organisation>/` are that shipped organisation's own
  output, so their tests find it by the folder's name (`ownedOrganisations`),
  call `withShippedProfiles`, which swaps the checkout's `profiles/` in for
  that test and selects the organisation, and SKIP when there is no such
  folder: the goldens go with the profile, and a test file names no
  organisation. `dev/check-public-tree.sh` (CI job `public-tree`) runs the
  whole suite in a copy with every overlay and archive-only path deleted --
  the classes `dev/path-classes.txt` lists, among them `profiles/`,
  `plugins/org-*`, `tests/fixtures/org-*` and their marketplace entries -- so
  a test that quietly depends on one fails there rather than at the
  repository split.
- **`doctor.sh` reports an unresolvable setup**, so somebody whose config
  predates the second profile learns it there rather than mid-command.

**The generalisation boundary is a test, not a convention.** No company-specific
value lives in Go source: hostnames, project keys, repo names, the product
description and the always-shown custom field are all in an organisation's
profile under `profiles/`, and `TestNoCompanySpecificValueInGoSource`
derives what to look for from **every confidential profile in the checkout's
`profiles/`** (else `$ANTLER_BOUNDARY_PROFILES`, else it skips and says so) so
it cannot go stale. Adding a company value to Go source fails that test.

Deriving from one profile would have left a second organisation's hosts,
credential keys and repositories free to appear in Go source uncaught, which is
what `Document.Confidential` promised in its own doc comment from the start. A
source may also declare itself `public`: `gitlab.com` names no organisation, it
appears in ordinary comments about the GitLab adapter, and deriving a term from
it would make the check fire on those — which is how a boundary test gets
switched off. Its credential key and repositories stay confidential regardless.

**`public` is legal only for a host that is its own registrable domain** —
`gitlab.com`, the parent of `api.github.com` — never for a host with an
organisation-bearing subdomain, such as `code.<org>.example`. That is a
harder switch-off than `SharedDomain`: `SharedDomain` still leaves the host
itself forbidden and only carves the shared suffix off it, where `public`
drops the whole host. `suffixTermsFor` enforces the distinction structurally
— a public host with more than one label beyond its registrable domain and no
declared `SharedDomain` keeps its host term regardless of the flag — and
`TestAConfidentialHostWithAnOrganisationLabelMayNotBePublic` walks every
shipped profile for the mistake, generalising what
`TestNoShippedCloudSourceIsMarkedPublic` used to check for `.atlassian.net`
alone.

**One confidential profile is enough, and each one must contribute** (#93).
The check used to fatal below two confidential profiles, which blocked the
documented way to remove an organisation: delete its profile. What that floor
was actually reaching for — a profile silently contributing nothing, which
would mean its values were free to leak into Go source uncaught — is now
`termsOfProfile`'s own per-profile assertion
(`TestEveryConfidentialProfileContributesAtLeastOneTerm`), so
`confidentialTerms` only requires at least one confidential profile to exist
at all. The settings sections it reads project keys and repo lists from are
no longer a hardcoded `{"jira", "bitbucket", "confluence", "gitlab"}` either:
`sectionsOf` collects them from each organisation's own `defaults` keys in the
document, so a profile that defaults a section under a kind this repo has
never shipped is still covered.

**It covers the goldens too, and they have one owned folder.** A golden is a Go
test's expectation written down where the compiler cannot see it, so a profile
value in one is the same defect as a profile value in a constant — and it was
the live one: the scanner walked `.go` only, and `TestGroupHelpMatchesItsGolden` (since replaced by `TestEveryHelpMatchesItsGolden`)
said in its own comment that its expectation was not profile-neutral. `scanTreeFor`
now also walks `.txt` and `.json` under `tests/fixtures/`, and every file under
`skills/` that is not in the organisation tier.

- **`tests/fixtures/org-<organisation>/` is the owned unit**: goldens that *are*
  a shipped organisation's own output — `antler context` resolving it, `antler
  config`'s effective view, `antler whoami`'s rows. Deleting it together with
  its profile removes the organisation from the repo; both are overlay paths.
  Its `context/ambiguous.txt` is there for a subtler reason: the ambiguity it
  renders *is* the shipped profile being present, so its candidate list names a
  project of that profile's, and no fixture can shadow that — clashes resolve
  per source, organisation and project **name**, so a shadow would have to
  re-use that profile's own names and would fail the scanner itself. The
  folder's name is the exemption, so
  `TestEveryOwnedFixtureFolderBelongsToAShippedOrganisation` holds it to an
  organisation a shipped profile declares, as the organisation plugins are.
- **A golden that only *happens* to render under the shipped profile is
  neutralised instead**, by running its test under a fixture profile
  (`tests/fixtures/profiles/example.json`, selected with `$ANTLER_PROFILE_PATH` and
  `$ANTLER_PROJECT`). That is what the group helps do now.
- **One fixture exemption, carrying its reason in `exemptFixtures`**, pinned
  at that count by `TestTheExemptionListIsExactlyWhatWasDecided` so a second
  cannot be slipped in. There were four. `tests/fixtures/help/` and
  `tests/fixtures/wrap/` were exempt because the two values in them that no
  config file could reach — the product description and the always-shown field
  label — made neutralising them mean editing the behavioural specification.
  `wrap/` is gone with `internal/argparse`, and `help/` is captured from the
  binary under `tests/fixtures/profiles/example.json`, so both of those values
  are now the fixture profile's own and the corpus is scanned like everything
  else. The fourth was the fixtures root, which could **not** be neutralised:
  `dev/mkfixture.py` rebuilt those files from recordings that are gitignored and
  absent, so there was nothing to regenerate them from, and every one had a
  Python consumer and no Go consumer. So the sixteen of them that no Go test
  read were deleted rather than neutralised, the two that are read
  (`pr_diff.json`, `replay-keys.json`) carry no company value, and the root is
  scanned like everything else.

- **The organisation tier is the second exemption, and it is a place**:
  `plugins/org-*/skills/`. Anything put there is not scanned, so
  `TestEveryOrganisationPluginBelongsToAShippedOrganisation` is what stops a
  directory being created there to switch the check off -- every
  `plugins/org-<name>` must name an organisation a shipped profile declares.
  `qa-testng-conventions` is why the tier was an explicit seven-entry list
  before (it is named for the repository it covers, not for the organisation,
  so no organisation-prefix rule would have caught it) and why it is a place
  now rather than a name rule: where a skill lives decides its tier.
  `AGENTS.md` is scanned as the tool tier it mirrors. It used to be exempt,
  because its examples were one organisation's own; D4 of the skills-tiering
  design keeps it one file, so it could not be split into tiers instead. Its
  examples are placeholders now, which makes it one more file promising to name
  no organisation, and one more place that promise is checked.

`TestTheBoundaryScannerActuallyBites` plants a value in each file type and in
each exempt location, because a widened scanner that never fires on the new
types would pass every old case and enforce nothing where the values actually
were. The skills half is planted the same way, in each tier that promises to
carry none.

**A person is a second boundary, and its list lives outside the repository**
(#79). No profile carries a person, so the scanner above cannot see a
colleague's login: two reached `docs/antler.md` and sat there through every
phase. A shape check cannot stand in for this. Logins here come as both
`initial.surname` and `firstname.lastname`, and the second looks exactly like
`config.Load` in prose. Adding a roster to a profile would put personal data in
a shipped file in order to keep personal data out, which is worse than the leak.
So `TestNoPersonsLoginReachesTheRepository` (`pkg/config/people_test.go`)
reads a roster only the maintainer's machine has:

- **Where:** `$ANTLER_PEOPLE`, else `people.local` beside the user config. It is
  deliberately not `$ANTLER_CONFIG`'s directory, so a test that points ANTLER_CONFIG
  at a temporary file cannot switch the check off.
- **What it checks:** every file git would ship, via `git ls-files`, not a walk
  (a walk would descend into other worktrees). That includes `docs/`,
  `CLAUDE.md` and the organisation tier: the tier may name hosts, not people.
- **Output:** a hit reports the roster line, never the name.
- **No roster:** the test SKIPS, so CI never runs it. `doctor.sh` warns when the
  roster is absent, because a green suite cannot show that.

Its first run cleared a dead reviewers recording and two plans' worth of
colleague logins. It also showed that the git history still carries them, and
nothing here changes that.

**The public tree is scanned the same way, only wider** (`dev/term-scan.sh`,
which `dev/check-public-tree.sh` runs on its stripped copy). The scan is
`pkg/config`'s `TestThePublicTreeNamesNobody`, a test-only entry point the
script runs with `go test -run`, so it derives terms with `profileTerms` and
matches them with `boundedTerm` -- the boundary test's own functions -- rather
than a second scanner's rules that would drift from them. What it adds:

- **Every file and every line**, not only Go source and goldens, the file's
  path included, and with `--commits` a repository's authors, committers,
  messages and ref names, every line each commit adds and every path it
  changes, and its notes: a split's output is published whole, and a term
  one commit adds and the next removes is gone from the tip but not from the
  history a merge publishes. A shallow clone is refused, since its history
  stops where the clone did.
- **Names.** It also derives each confidential profile's own name and its
  organisations', sources' and projects' names and roots. The boundary test
  cannot: the private tree names its organisations on purpose in the
  marketplace's plugin entries and in each organisation plugin's manifest,
  which only the public copy drops.
- **More sources**: the repository's profiles read before the copy was
  stripped, the installed ones (`profileSearchPath`), a term file (`--terms`,
  or `$ANTLER_TERMSCAN_TERMS`, which is how CI hands it a secret), the people
  roster above, and the git identity of whoever runs it -- its name, its
  e-mail address, and the address's local part from six characters up (the
  account name a URL or a ref carries; a shorter one is too likely a word) --
  less any value carrying the module path's owner, the project's own public
  identity.
- **Output**: a hit names a location and the term's source and number
  ("repository profile 2 (….json), host 1", "people roster, line 14"), and every
  line is then redacted of every term in any case, because a path or a
  profile's file name can carry one. Without a roster the last line says the
  tree is not ready to publish, and changes no exit.

**One rule matches a term everywhere** (`boundedTerm`): bounded by characters
that are not letters or digits, so a dot, hyphen, slash, @ or underscore is a
boundary and a host's subdomain, an e-mail's domain or a key the replay
recorder joined into a file's name with underscores is still found, while a
longer identifier is a different one; an escape sequence bounds it too, though
it ends in a letter or digit -- a JSON or Go string's `\n`, `\t` or `\u003d`,
a URL's `%3D` -- because recorded responses and goldens are where an
organisation's key follows one; an identifier in any case, prose (an
always-shown field, a description) as written, because the same words in
lower case are ordinary English. It replaced a substring match that could not
hold an organisation's own name as a term at all, since a short name fires
inside ordinary words; the escapes and the underscore give back what that
substring match found and a word boundary alone did not, and the public tree
measured 0 hits after they were added.
`TestATermIsMatchedByTheBoundedRule` holds each clause.

**Help output is graded against the binary, and cobra renders it.**
`tests/fixtures/help/` holds one golden per registered command path --
`_root.txt`, `<name>.txt`, `<group>-<verb>.txt` -- captured from `antler` itself
under `tests/fixtures/profiles/example.json` and graded by
`TestEveryHelpMatchesItsGolden` (`internal/cli/help_golden_test.go`). Regenerate
with `go test ./internal/cli/ -run TestEveryHelpMatchesItsGolden -update` and
**read the diff**: a golden is a specification, and this one is captured rather
than frozen, so the thing under review is the binary.

The list of cases comes from `registry()`, so a command added without a golden
fails the build and a reordered registry rewrites `_root.txt`. The test refuses
two commands that would share one golden name, because `-update` would
otherwise leave whichever ran last.

It replaced `internal/argparse` -- 578 lines porting argparse's column
arithmetic and Python's `textwrap`, including `break_on_hyphens`, so that
`--help` matched `bin/antler-py` byte for byte. That was a real requirement while
`dev/parity.py` existed and it outlived both of them: 51 of the 52 goldens
graded a frozen `parser.json` dump with the Go binary out of the loop entirely,
and six had drifted from what `antler` actually printed. Cobra owned the tree,
parsing, dispatch and completions the whole time; it owns the rendering now.

`internal/cli/usage.go` is the whole of it, and adds three things to cobra's
stock template, each because dropping it would lose something the tool already
said: an `Arguments:` section (cobra has no notion of a documented positional,
and eight commands document one), `name (alias)` rows in a listing (`mine
(assigned)` is how a second name stays discoverable -- the root help golden
pins it), and wrapping to `$COLUMNS`. A
usage error is still exit 2 with `antler <path>: error: <msg>` as its last line,
because SKILL.md tells agents the exit code is what they read; the usage block
above it is cobra's.

**Unlike the help goldens, the profile schema's are frozen, one per minor.**
`tests/fixtures/schema/profile-<major>.<minor>.txt` is the key list a schema
minor shipped with, graded by `TestTheSchemaMinorIsBumpedWithEveryNewField`
(`pkg/config/schema_test.go`). `go test ./pkg/config/ -run
TestTheSchemaMinorIsBumpedWithEveryNewField -update` writes the golden for
`CurrentSchema` only when it is missing -- that is, after a new minor is
declared -- and never rewrites one that exists, because a minor already shipped
is read by every antler that shipped it and its keys cannot change.

**A pure function is graded against a table, not against a hand-written
expectation.** The tables were dumped from `bin/antler-py` by `dev/dump-*.py`, both
now deleted — the risk they addressed was a shape both implementations agree
about while neither matches what the function actually did. The tables remain,
frozen, and a Go test replays each. Three carry real risk and are worth knowing
about:

- **the coercion table** (`tests/fixtures/jira/`) — what a `--field
  <id>=<value>` becomes for each field schema, refusals included. A wrong shape
  is not rejected with a useful message; it is a 400 naming an internal field
  id, or a value stored as something else.
- **the anchor table** (`tests/fixtures/anchor/`) — the inline-comment anchor,
  rail 12. Eight diff payloads, 14 ranges of which 7 must be refused, 6 anchors.
  An anchor Bitbucket dislikes is accepted and silently orphaned, so this is the
  one place in the tool where being wrong produces no error at all.
- **the wrap table** (`tests/fixtures/tui/wrap-cases.json`) — `wrap_text` is the
  function this file names as having collapsed the diff viewer's column
  alignment *while its unit test kept passing*, because the test asserted what
  its author believed rather than what the function did. A hand-written
  expectation would reproduce the same belief. It lives under
  `tests/fixtures/` rather than `internal/tui/testdata/` because the
  company-value scanner skips any directory named `testdata`, so a golden there
  would sit outside the boundary check. Its sibling
  `tests/fixtures/wrap/textwrap-cases.json` graded `internal/argparse`'s port of
  Python's `textwrap` and went with it.

**The corpus is frozen, and is now the specification rather than a record of
one.** See `tests/fixtures/README.md`. The old instruction here was *"regenerate
a table if `bin/antler-py` changes; never hand-edit the JSON"*, and Phase 5 plan 4
makes both halves false: there is nothing left to regenerate from, and editing
is the only way a golden can change. What survives is the intent behind the
second half — a change to a golden is a change to the specification, carries its
reasoning in the commit message, and is reviewed as one. `tests/fixtures/anchor/`
is the table to be most suspicious about, because a wrong anchor produces no
error at all.

**A golden can age while git reports nothing, and that outlived the port.** The
lesson was learned on a merge of master into the port branch: it conflicted on
exactly one line, the `__version__` bump, and then failed 50 of 113 parity
cases. Forty-nine were a reworded `--max-chars` help string; the fiftieth was
`mergeable=False` against Python's new `mergeable=false`, which was the bug that
change existed to fix. Three more of the same commit's fixes were invisible to
the gate because no case covered them.

Parity is gone, so the specific mechanism is too — but the shape is not. A
golden is an expectation stored where the compiler cannot see it, and the only
thing that now notices one going stale is a test reading it. The help corpus
proved the point twice over: `tests/fixtures/wrap/textwrap-cases.json` could not
be regenerated by anything in the repo and sat four help strings out of date
until somebody looked, and 51 of the 52 help goldens beside it graded a frozen
parser dump rather than the binary, six of them wrongly. Both are gone; what
replaced them grades the binary. When you change behaviour, ask which goldens
describe it rather than waiting to be told.

**`--dry-run` does not grade a request, only the body a command built.** Fixture
replay does not see one either. So where a write's correctness *is* the request
— `pr edit` re-sending `reviewers`, which Bitbucket reads an omission of as
"clear the list" — the test runs the command against an `httptest` server and
asserts what arrived. `Env.aimClientAtTest` is the seam for that, unexported and
nil outside a test.


## The public API

History for #260: `pkg/` is what an app outside this repository may import,
and `internal/cli` runs on it. The reasons for its boundary are in
`rails.md`, "The public API's boundary". The packages were moved with
`git mv` and their importers rewritten; no `internal/` package re-exports a
`pkg/` one, and the help goldens and the replay corpus did not move.

| `pkg/` package | Was |
|---|---|
| `pkg/jsonorder` | `internal/jsonorder` |
| `pkg/markup` | the converters in `internal/render`: `Row`, `WikiToLines`, `WikiToText`, `MarkdownToLines`, `MarkdownToText`, `HTMLToText`. `render.Guard`, `Line`, colour and `Fit` stay internal. |
| `pkg/config` | `internal/config`, whole |
| `pkg/transport` | `internal/atlas` |
| `pkg/forge`, `pkg/tracker`, `pkg/wiki` and their adapters | `internal/{forge,tracker,wiki}/...` |
| `pkg/client` | the contract registry, adapter opening and query building from `internal/cli` |

`pkg/markup` and `pkg/jsonorder` exist because an exported field whose type a
caller outside the module cannot name is not an API: `tracker.Doc.Rows` is
`[]markup.Row` and `tracker.Fields` is a `jsonorder.Object`.

**`pkg/config` moved whole**, because its profile model, resolver, discovery,
markers and `git` calls call each other's unexported helpers, and narrowing it
inside a move would have been a rewrite of the configuration layer hidden in a
refactor. It gained `AssembleFrom`, which takes the user's parsed config, the
discovered documents and a `ResolveInput`, and whose resolution and effective
view depend on nothing read from the process; `Assemble` is the desktop
wrapper that reads them. Narrowing the package to that loader is a separate
change.

**`pkg/transport` is `atlas` with the process taken out of it.** Everything it
exported keeps its name. It takes a `SecretStore` that answers for an origin
(`Credential` and `Origin` moved in from `internal/secret`, so the vault's file
format is unchanged) and an `Options{Replay, Record, RateDir, UserAgent}`, and
reads no `ANTLER_*` or cache variable: `internal/cli`'s `cliOptions` reads
`ANTLER_HTTP_REPLAY`, `ANTLER_HTTP_RECORD` and `cache.Dir("rate")` when
`newClient` builds a client. That is construction time rather than per request,
which only differs for a client that outlives a change to the variable, and
`antler tui --fixtures` sets the replay variable before building one.

**`pkg/client` took what decides something about a host from configuration
alone**, and left what carries CLI state or CLI wording. It holds the contract
registry (`Contracts`, `ContractFor`, `ServesRole`, `WritesRole`), `Opener`
(`Code`, `Issues`, `Wiki`, `CodeWriter`, `IssueWriter`, `Deps`) and `Dial`, and
the query builders (`IssuesJQL`, `MineJQL`, `ChooseIssueQuery`, `CQLQuery`).
Where a moved function's error had the CLI's words, the error is typed and a
same-named wrapper in `internal/cli` renders today's sentence. What stays
internal: routing (so `Env.route` is still the only place a key picks an
organisation), the seen state, the CI adapters, `internal/jira`'s field cache,
and `internal/create`.

**Versioning.** `pkg/` is v0.x and may break; `apidiff` starts at v1.0.0. It is
one module, the root one: a nested `pkg/go.mod` would need a `replace` in the
CLI's own build and make every `pkg/` change a two-module commit. The first tag
would be `v0.1.0`, on the public repository's master after the split, not in
this one, whose `origin` the module path does not name. Nothing is tagged
here. Consequence for releases, recorded and not acted on: the CLI's own
version must not be tagged as a bare `vX.Y.Z` in that repository, because any
bare semver tag reads as a `pkg/` release (and `v2.*` is invalid without a
`/v2` path); `cli/<version>` is one form that avoids it. Before v1.0.0:
narrow `pkg/config`, unexport `SetSchemeForTest`, and decide routing's public
form.
