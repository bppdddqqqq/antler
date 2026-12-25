# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Scope of this file

This is about **developing the toolchain**. For *using* `antler` against the
servers a machine is configured for, the instructions live in `skills/antler/` (Claude Code:
`SKILL.md` and the references it points at) and `AGENTS.md` (every other
harness) — read one of those, not this file, when the task is "read ticket
PROJ-355" or "approve PR 823".

## Confidentiality

Three kinds of thing never enter this repository, and antler itself leaves
nothing in anyone else's unless their organisation says it may.

**An organisation's values.** A host, a project key, a repository, a credential
name, an organisation's own name: none of them goes in Go source, a golden, a
skill, `AGENTS.md`, a manifest, an example or the docs. antler addresses roles,
never hosts, and a profile is configuration, read where it is installed.
`TestNoCompanySpecificValueInGoSource` derives its terms from every
confidential profile it is given (the checkout's `profiles/`, else
`$ANTLER_BOUNDARY_PROFILES`) and fails on one in the files it scans;
`dev/check-public-tree.sh` runs the same derivation and match over every file
of the public copy and, given a repository, its commits — their metadata and
every line each adds — and its tags and notes (`dev/term-scan.sh`). A hit
names where its term came from, never the term.

**A person's data.** A colleague's login, a name, an e-mail address. The
roster that catches one lives outside the repository — `$ANTLER_PEOPLE`, else
`people.local` beside the user config — and never in it; with it,
`TestNoPersonsLoginReachesTheRepository` checks every file git would ship, and
the term scan reads it too, beside the git identity of whoever runs it.
Without one the scan's last line says it ran without the roster: such a tree
is not ready to publish. Fixtures use placeholders (`pat.sample`, `acme`,
`example.invalid`).

**A secret.** A token, a vault, a real `config.json`, a `.env`: a credential
lives only in the vault (the rails, below), and `.gitignore` blocks the usual
names.

**What is public is one file's call.** Every path is public unless
`dev/path-classes.txt` calls it `overlay` (a fork's own: an organisation's
profiles, plugin and goldens, named `org-<organisation>`; the fork's own rules
and CI, named `overlay-*`) or `archive` (the history this tree was split from).
`dev/path-classes.py` is its one reader: `dev/check-public-tree.sh` strips by
it, and CI refuses an overlay or archive path in the public repository by it.
A test that grades one organisation's own output finds that organisation by
its folder's name (`tests/fixtures/org-<organisation>/`) rather than spelling
it.

**What antler leaves in a work repository: nothing, by default.** That is the
confidentiality rail the product keeps for its users, and `trace` is how an
organisation states it. Under `none` — what an undeclared trace reads as —
`context --init`'s `.antler.json` marker is excluded via the exclude file git
itself names for this working tree (`git rev-parse --git-path info/exclude`) —
`.git/info/exclude` for a plain clone, or, inside a worktree,
`worktrees/<name>/info/exclude` under the **main clone's** gitdir (not
reachable by walking down from the worktree's own `.git`, which is a file
naming the main gitdir, not a directory) — never the tracked `.gitignore`, and
`doctor.sh` fails on a committed marker, `.antler/project.json` or a
repository-scoped plugin setting in a clone it knows of (a project's roots or
a pinned clone).

**There is exactly one relaxation of it: `trace: tracked`.** An organisation
whose OWN profile declares `"trace": "tracked"` (schema 3.1) lets its
repositories carry a committed marker (`antler context --init --tracked`), a
committed `.antler/project.json`, and its plugin enabled in the repository's
own `.claude/settings.json`. Nothing else can declare it — not a project
config, a marker, an overlay or a repository — an undeclared trace reads as
`none`, and a project binding several organisations is `tracked` only when
every one is. Ticket and wiki text still never enters a work repository under
`tracked`.

**A fork's own rules.** Any file in `.claude/rules/` — public Antler ships
none — is a fork's rules for its agents, such as where its toolchain may be
named and where a live write may be tried. Claude Code loads each with this
file; a harness that reads this file and not that directory reads them before
its first commit.

## Verifying a change

`go test ./...` is the suite, and it runs without a network, a terminal or any
server. Anything that reaches the network is still exercised by hand, with
`--dry-run`. The check is:

```sh
go test ./... && go vet ./...   # the whole suite
./dev/build-go.sh           # bin/antler is gitignored; a fresh clone has none
./dev/check-ios-build.sh    # pkg/ builds for ios/arm64 (CI runs the same)
./doctor.sh --dev           # full health check, the developer checks too; exits non-zero on a real problem
./doctor.sh --offline       # skip the host probes (no server); without --dev, what a user sees
./dev/check-public-tree.sh  # the suites with every overlay and archive path removed, then the term scan
./install.sh --dry-run      # what the installer would do, changing nothing
claude plugin validate .                          # the marketplace manifest only
claude plugin validate .claude-plugin/plugin.json # the plugin manifest and its contents (skills, hooks)
antler whoami               # end-to-end: every PAT + active config (needs the servers)
python3 dev/tui-walk.py --bin "$PWD/bin/antler" --keep # the TUI walked against canned JSON, no server; says where it kept the corpus
ANTLER_PROFILE_PATH=<kept>/profiles ANTLER_CONFIG=<kept>/config/config.json \
  ANTLER_PROJECT=walk antler tui --fixtures <kept>/r --read-only # that corpus by hand (docs/antler-tui.md, "--fixtures")
```

**`setup-tokens.sh` and `doctor.sh` are profile-driven, and must stay so.**
`setup-tokens.sh` is a shim for `antler auth setup` since the vault landed, and
`doctor.sh` reads `antler auth list --json`. Between them they still derive which
credentials to prompt for and which hosts to probe from the profiles rather than
from a list of their own, so a profile is the only place a host or a credential
service name is written down. They each used to carry the shipped profile's
three keys as a literal here-string, which is why a second organisation's tokens
had nowhere to live — the last thing that stood in a second profile's way. `TestContextListJSONCarriesWhatTheSetupScriptsNeed` pins the
shape those scripts read, because nothing else in the Go suite would notice it
changing.

`doctor.sh --dev` confirms each tool resolves *through PATH back into this
checkout* — a stale symlink from an older location is reported, not silently
used. `doctor.sh` on its own also diffs installed skills against the checkout;
`--dev` is where every check only a developer of antler can act on lives
(the roster, worktree links, the checkout's profiles and completions,
contract versions), so a user's run carries none of them.

The tests deliberately avoid curses and the network, so a renderer can be
wrong on screen while its unit test passes — `wrap_text` collapsed the diff
viewer's column alignment for exactly that reason. Check a pane change in a
real terminal, not only in the suite.

For the Go TUI that gap is narrowed rather than left open: `internal/tui`'s
frame harness renders the screen and checks its shape and its content against
goldens. See `docs/architecture/tui.md`, "Testing a screen: the frame
harness". It is not a
substitute for the terminal walk — it cannot see an escape sequence or a
resize — but a layout defect now has to survive it first.

Exercising a write path without mutating anything: every mutating command accepts
`--dry-run`, which prints the exact request and sends nothing.

## Edit-to-effect loop

- `bin/antler` is **compiled**, and is the only thing in `bin/` now. A change to
  `cmd/`, `internal/` or `pkg/` needs `./dev/build-go.sh`; `bin/*` is symlinked into
  `~/.local/bin` and the symlink already points at the output, so `install.sh`
  does not need re-running for it. The symlink is also why a branch switch
  changes your tools: the binary a worktree builds is the one PATH finds.
- `skills/*/` is **copied** into `~/.claude/skills` by `install.sh` — harnesses
  discover skills by walking the directory, so a skill edit needs another
  `./install.sh`. Installed as a Claude Code plugin instead, skills are also
  copied — once, into `~/.claude/plugins/cache/`, not kept in sync afterward —
  so a skill edit there needs `claude plugin update antler`, not
  nothing. `doctor.sh` reports which route is in use.
- `hooks/*` is **symlinked** into `~/.claude/hooks`, like `bin/*` rather than
  `skills/*/` — so an edit to `hooks/antler-write-guard` takes effect immediately,
  with no `./install.sh` needed to pick it up. That file is a POSIX `sh` front;
  the guard itself is `antler __guard`, compiled into the binary
  (`internal/guard`), so an edit to the guard's logic needs `./dev/build-go.sh`
  like any other Go change, and no Python is involved. The front asks each
  `antler` it resolves, in order: `$ANTLER_WRITE_GUARD_BIN` if set, then
  PATH, then `${CLAUDE_PLUGIN_ROOT}/bin/antler`, and takes the first answer
  that opens with the protocol line `--front` asks for. A binary that cannot answer `__guard` (an older build, a stand-in that
  exits 0) does not end the search; once none answers, the front blocks
  (exit 2) every call naming `antler` rather than failing open. The guard's
  cases are `tests/fixtures/guard/cases.json`, recorded from the Python guard's
  suite and run by `internal/guard` and `internal/cli`.

## Where the reasoning lives

This file is the operational core. The design reasoning behind every rule
below is in `docs/architecture/`, under the same section headings it had here,
so a code comment citing "CLAUDE.md's <section>" finds it there:

| File | What it holds |
|---|---|
| `docs/architecture/rails.md` | the name before antler; every rail with its reason; the shared flags; the seen-mark gate; Bitbucket and GitLab quirks; the write set as data |
| `docs/architecture/tui.md` | `antler tui`'s rails, its seams, caching/429/debounce rules, multi-organisation boards, the frame harness |
| `docs/architecture/configuration.md` | the reasons behind `docs/configuration.md`'s rules: the boundary-scanner keys, a second CI source, older builds reading newer schemas, a pack's project, the credential's host binding, where `setup` puts a project key |
| `docs/architecture/write-queue.md` | the write queue's mechanism: the one send site, states and storage, the stored directory, write numbers, the origin check, cards and the result message |
| `docs/architecture/orchestrator.md` | the PR review routine's design: each verb, the fixed limits, the state directory, a tick, rework and retries, the preflight, what its agents may do |
| `docs/architecture/docs-sync.md` | why the docs are tiered, the write-command lists, completions |
| `docs/architecture/go-port.md` | history: parity, `--json` vs `--json-raw`, command groups, the adapter write path, profiles at runtime, the boundary scanner, goldens |
| `docs/architecture/dependencies.md` | every Go module and why it earned its place; the `go` directive floor |

**Read the relevant one before changing that area.** A rule here that names a
test is a claim, not proof: grep for the test and make it fail before relying
on it.

## The rails, one line each

Breaking any of these is a defect even when the suite stays green.

- **Every mutation goes through one gate.** `write.Confirm` mints an
  `Approval`, `write.Call` requires it; without a terminal it refuses unless
  `--yes`. Never route around it, never hand-roll a mutating request. Every
  mutating command takes `--dry-run`. In the write queue what passes it is the
  person's press, or their standing `/antler-auto-approve`, which only
  `mod/queue/auto.ts` spends.
- **A credential is never stored in the clear, put in argv, printed, logged or
  read from an environment variable.** One exception, asked for by name:
  `antler context --export <file>` writes the resolved project's tokens
  unencrypted, to a new 0600 file, and only at a terminal. No `--token` flag on
  any `antler auth` verb, ever. **It is sent only to the host it was stored for**: the vault
  records that host beside the secret, `transport.New` refuses any credential
  whose host is not the one it sends to (an empty one included), whichever store
  supplied it, and the vault's own judgement lives in
  `internal/secret.Credentials`, the command line's store: one stored before the
  binding is judged there by the configuration under the account's own home with
  every variable ignored (`config.TrustedCredentialHosts`).
- **The seen marks advance only when stdout is a terminal**, and a listing,
  `antler status` or the TUI never advances one. Reads go through
  `(*Env).loadState`, writes through `(*Env).markSeen`, keys through
  `refs.go`'s `issueRefKey`/`prRefKey`.
- **A command addresses a role, never a host.** No company value (host,
  project key, repo, credential name) in Go source or goldens — the boundary
  scanner enforces it. A profile is configuration, never `//go:embed`ded, in
  `cmd/`, `internal/` or `pkg/`.
- **`pkg/` is the public API.** It imports no internal package outside its
  allowlist (`TestPkgImportsStayInsideTheBoundary`), builds for iOS
  (`./dev/check-ios-build.sh`), and holds no gate and no `Sender`. The vault's
  host judgement stays in `internal/secret.Credentials`, and `transport.New`
  refuses any credential not bound to its host.
- **A bare key never reaches a non-primary organisation**; `Env.route` is the
  only place a key picks its organisation, and a claim never asks a server.
- **A repository's `.antler/project.json` or committed marker is untrusted
  input**: it may not name hosts, credentials, contracts or `trace`, and may
  not move a directory the person placed. Likewise a pack's project may name
  only that pack's own organisations as primary, and a document on
  `$ANTLER_PROFILE_PATH` may not move a credential or place another
  organisation's project. `$ANTLER_CONFIG`/`$XDG_CONFIG_HOME` (and a key no
  loaded profile claims) cannot move one either: the credential's own bound
  host decides, not the configuration that names it.
- **One HTTP path.** The JSON call dies on HTML (that is how an SSO portal is
  caught); downloads go to `.part` and rename on success; a cross-host
  redirect drops every auth header. Rate limits are per HOST and per machine;
  a 429 is retried by every client method except `Send`.
- **Custom fields resolve by name**, never a hardcoded id; absent stays
  distinguishable from empty.
- **Server text cannot drive the terminal**: all text output goes through
  `render.Guard`, single-line fields through `render.Line`.
- **Bookkeeping never fails a read**, and the cache holds only what can be
  re-fetched. Downloads never default into the working directory.
- **A capability not every host has is an optional interface**, asked for by
  type assertion and refused by name — never approximated.
- **Bitbucket's `PUT` clears omitted reviewers** (rail 11,
  `bitbucketv1.Adapter.EditPR` re-sends them); **GitLab's is a patch** (send
  nothing). A wrong Bitbucket anchor orphans silently (rail 12,
  `PrepareAnchor`).
- **The TUI never becomes a second implementation.** It calls the adapters;
  the execute half of each writer factory is reachable from one place
  (`modal.go`'s `confirmed()`); no closure captures `*model`; `Init()` has a
  value receiver.
- **A `--json`/`--json-raw` shape change gets a `CHANGELOG.md` entry**, additive
  ones included.

## Adding a tool

The installer discovers everything by convention — **never add a per-tool branch
to `install.sh`**. Drop files in and re-run it:

```
bin/<name>                          executable   -> ~/.local/bin/<name>   (symlink)
skills/<name>/SKILL.md              Claude skill -> ~/.claude/skills/<name>/ (copy)
plugins/org-<org>/skills/<name>/    organisation skill -> enabled per clone at local scope (see install.sh)
hooks/<name>                        agent hook -> ~/.claude/hooks/<name> (symlink)
hooks/<name>.py                     that hook's Python, installed beside it, never wired
config/<tool>/config.example.json   config seed  -> ~/.config/<tool>/config.json (if absent)
docs/<tool>.md                      reference
tests/                              unit tests (run them; they are not optional)
```

A file in `bin/` other than `antler` is still linked, with a warning: the write
guard reads only `antler`, so any other program put on PATH from there writes
with nobody asked. Then add a row to the README table, and a section to
`doctor.sh` if the tool needs its own health checks. Destinations are overridable via environment variables —
`./install.sh --help` is the authoritative list, not this file — so respect
those rather than hardcoding paths.

## Keeping the docs in sync

A behaviour change usually needs updating in more than one place; they serve
different readers and drift silently (full reasoning in
`docs/architecture/docs-sync.md`):

| File | Reader |
|---|---|
| `docs/antler.md` | humans — full `antler` command reference |
| `docs/getting-started.md` | humans — the first read: one workspace through `antler setup`, what it writes, `--for`, what `doctor.sh`'s verdict means; a change to setup's questions or output, or to doctor's marks or last line, changes it |
| `docs/configuration.md` | humans — the reference behind getting-started: the profile format, the resolution rules, where a project key belongs, packs; reasoning goes in `docs/architecture/`, not here |
| `docs/antler-tui.md` | humans — the terminal browser's keymap and views, for `antler tui` |
| `docs/write-queue.md` | humans — the plugin's write queue: what a person sees, how they decide, what is and is not queued; its mechanism is `docs/architecture/write-queue.md` |
| `docs/orchestrator.md` | humans — the PR review orchestrator (Experimental): how to start, decide, watch and stop it, and what it never does; its design is `docs/architecture/orchestrator.md` |
| `skills/antler/SKILL.md` and `skills/antler/references/*.md` | Claude Code — `SKILL.md` is the core every trigger loads: when to reach for `antler`, addressing, the write lists and the write rule, the guardrails, and the index of references; each reference is one subject (pull requests, issues, hosts, CI, wiki, writes in full, setup, troubleshooting, the command lines) an agent opens when its first line says to. Names no organisation |
| `plugins/org-<name>/skills/org-<name>/SKILL.md` | Claude Code — one organisation's facts: hosts, keys, repos, what must never reach a shared server |
| `AGENTS.md` | other harnesses — harness-neutral mirror of the **tool tier only**, and the one place the write-command count lives for them |
| `README.md` | setup and layout |
| `CHANGELOG.md` | whoever reads `--json` with a program — **every `--json`/`--json-raw` shape change gets an entry** under "Unreleased", additive ones included, because a moved field fails silently |
| `.claude-plugin/*.json` | Claude Code itself — the plugin's identity, its version, what arms the write guard, and the MCP server it declares |
| `docs/releasing.md` | whoever cuts a release — every place the version is written, the changelog move, the tag, checking the published assets, the tap, the marketplace entry; a change to the release workflow or to where the version lives changes it |

- **A version bump edits both** `internal/version.Number` and
  `.claude-plugin/plugin.json` (`TestThePluginVersionIsTheToolchainVersion`);
  `docs/releasing.md` is the whole checklist a release follows.
- **A new write command** is named, in backticks and in full, in the write
  lists of both `skills/antler/SKILL.md` and `AGENTS.md`, and the prose counts
  there are fixed; a local-only write goes in the local-write list. The suite
  grades both against `antler __write-commands`.
- **`skills/antler/` names no organisation.** One organisation's facts go in
  `plugins/org-<name>/skills/`; a method goes in a shared process skill.
- **Both `SKILL.md` and `AGENTS.md` tell agents never to run `antler tui`, for
  two reasons** — it hangs waiting for keystrokes, and the hung process can
  write. Keep both reasons in both files
  (`TestBothAgentFilesGiveBothReasonsNeverToRunTheTUI`).
- **The skill is a core and references.** What an agent needs on every use
  goes in `skills/antler/SKILL.md`; what it needs for one kind of task goes in
  the `skills/antler/references/` file for that subject, whose first line says
  when to read it. A new reference is named in the core's index and linked from
  `AGENTS.md`, which mirrors the core and points at the same files
  (`TestTheSkillsCoreIndexesEveryReferenceAndEachSaysWhenToReadIt`,
  `TestAGENTSLinksEverySkillReference`). Its Addressing, Reading and
  Guardrails sections are the core's word for word, so an edit to one is made
  in both (`TestAGENTSMirrorsTheCoresSharedSectionsWordForWord`).
- **Help output is a golden** (`tests/fixtures/help/`): regenerate with
  `go test ./internal/cli/ -run TestEveryHelpMatchesItsGolden -update` and read
  the diff. A golden change is a specification change.

## Conventions

- Config files never enter git — `.gitignore` blocks `config/*/config.json`,
  `*.pat`, `.env`. Only `config.example.json` is tracked.
- Commit subjects read as a sentence describing the change, not a type prefix:
  "Add pr-edit, and stop a description PUT from clearing reviewers".
- Comments in this codebase explain *why* a non-obvious rail exists (the
  write-guard block, the `--version`-is-not-persistent note). Match that when
  adding one.
