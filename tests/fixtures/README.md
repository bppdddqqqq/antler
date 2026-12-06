# The fixture corpus is the specification

Every table here was **generated evidence**: the Python implementation was the reference
implementation, `dev/dump-*.py` dumped what it did, and a Go test replayed the
dump. The value of that was never the file — it was that a hand-written
expectation asserts what its author *believed* a function does, and a dumped one
asserts what it *did*.

Phase 5 plan 4 deletes the implementation these were dumped from. So the
relationship inverts, and this file is that decision written down where the
files are:

**These tables can no longer be regenerated. They are the specification, not a
record of one. A change to a golden is a change to the specification and is
reviewed as one** — with the reasoning in the commit message, not as a routine
refresh.

`CLAUDE.md` used to say *"Regenerate a table if the Python implementation changes; never
hand-edit the JSON."* Both halves are now false: there is nothing to regenerate
from, and editing is the only way a golden can change. What survives is the
intent behind the second half — that nobody changes one casually.

## The one that matters most

`anchor/` is the inline-comment anchor table: eight diff payloads, fourteen
ranges of which six must be refused, six anchors. `CLAUDE.md` calls this the one
place in the tool where being wrong produces no error at all — Bitbucket accepts
a wrong line/side pairing and silently orphans the comment, so there is no
failure to notice. Treat a diff here as a bug report until proven otherwise.

`coerce/` (in `jira/`) is second: a wrong `--field <id>=<value>` shape is not
rejected with a useful message but with a 400 naming an internal field id, or is
stored as something else entirely.

## What is no longer covered

Amendment A5, recorded here because it is easy to over-read the sentence above.
The frozen corpus is **not the whole specification** any more. None of these was
ever Python's, so no golden here describes them:

- `antler context`, the `--for` flag, and roles
- the noun-verb command grouping
- `antler fields export` / `import`
- the normalised `--json` model for the seven code-host reads and the Jira
  reads (`--json-raw` is what grades the old contract)
- both forge adapters' writes
- `pkg/tracker` and its adapter
- GitLab's anchor contract, which was **measured against GitLab** rather than
  dumped from anything — and which found the documented `line_code` example to
  be wrong, the standing reason not to trust a published contract over a
  measured one

Those are graded by ordinary Go tests, request-level `httptest` assertions, and
the TUI frame harness. This corpus grades the surface the Python implementation had.

## The exceptions, and their provenance

- **`org-<organisation>/`** is the owned unit of one shipped organisation:
  goldens that *are* that organisation's own output, graded by tests that find
  it by the folder's name. It is exempt from the company-value boundary check
  on purpose, and deleting it together with that organisation's profile
  removes the organisation from the repo. Both are overlay paths
  (`dev/path-classes.txt`): the public tree has neither.
- **the root files** were mostly the Python TUI's `--fixtures` corpus, rebuilt
  by `dev/mkfixture.py` from recordings that are gitignored and absent. Nothing
  read them after the Go TUI started replaying `replay/<case>` instead, so they
  were deleted rather than kept exempt from the boundary check. What is left at
  the root is read by Go tests and scanned like everything else:
  `pr_diff.json` (the diff a line-anchored comment is graded against) and
  `replay-keys.json` (replay's request-to-filename keys).
- **`help/`** is the one table here that is *not* frozen, and it is the
  exception that proves the rule. Every other file was dumped from an
  implementation that no longer exists, so it can only be hand-edited; `help/`
  is captured from the binary itself, under
  `profiles/example.json`, by `go test ./internal/cli/
  -run TestEveryHelpMatchesItsGolden -update`. Regenerating it is therefore not
  a routine refresh either — the binary *is* the thing under review, so the
  diff has to be read before it is accepted, and the reasoning goes in the
  commit message exactly as for the frozen tables.

  It was exempt from the company-value boundary check until the two values in
  it that no config file could reach — the product description and the
  always-shown field label — stopped being unreachable: capturing under the
  fixture profile makes both the fixture's own. `wrap/` was exempt beside it and
  is gone entirely, with the `internal/argparse` port whose Python `textwrap`
  semantics it graded.
