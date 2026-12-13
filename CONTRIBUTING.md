# Contributing to Antler

Thank you for wanting to help. Antler reads and writes shared servers on
somebody's behalf — their issue tracker, their code review, their wiki — so
most of what follows is about keeping that safe while the code changes.

For a security problem, do not open an issue: see [SECURITY.md](SECURITY.md).

## Before you start

Open an issue first for anything larger than a fix, so the approach can be
agreed before the work. [CLAUDE.md](CLAUDE.md) is the full guide to changing
the code, written for human and agent contributors alike;
[docs/architecture/](docs/architecture/) holds the reasoning behind each rule.

## The gate

The suite needs no network, no terminal and no account on any server. Run
this before you open a pull request:

```sh
test -z "$(gofmt -l .)"                         # formatting
go vet ./... && go test ./...                   # the Go suite
./dev/check-ios-build.sh                        # pkg/ still builds for iOS
./dev/build-go.sh                               # bin/antler (gitignored)
./dev/check-public-tree.sh                      # the suite in a public copy, then a scan for organisation terms
python3 -m unittest discover -s tests -t tests  # installer, doctor, hooks, release scripts
./install.sh --dry-run && ./doctor.sh --offline --dev
```

The README's GIF is recorded with `dev/demo/` (see `dev/demo/README.md`).

When the change touches the terminal browser, also walk it against canned
data — it never reaches a server:

```sh
python3 dev/tui-walk.py --bin "$PWD/bin/antler"
```

When it touches the Nix package (`flake.nix`, `nix/`) or `go.sum`, and Nix is
at hand:

```sh
nix flake check                                 # builds the package: the Go suite, then the binary and the plugin's guard
```

When it touches the Claude Code plugin (`.claude-plugin/`, `mod/`, `hooks/`):

```sh
claude plugin validate . && claude plugin validate .claude-plugin/plugin.json
claude plugin test .                            # the mod's TypeScript suite
```

Anything that reaches a server is exercised by hand with `--dry-run`: every
command that writes accepts it, prints the exact request, and sends nothing.

The unit tests cannot see the screen. A renderer can be wrong in a real
terminal while its test passes, so look at a changed pane in one.

## The rails

These hold whatever else changes. Breaking one is a defect even when the suite
stays green; [docs/architecture/rails.md](docs/architecture/rails.md) has the
reason for each.

- **Every write goes through one gate** (`write.Confirm`, then `write.Call`):
  it asks first, refuses without a terminal unless `--yes`, and every mutating
  command takes `--dry-run`. Never hand-roll a mutating request.
- **A credential is never stored in the clear, put on a command line, printed,
  logged or read from an environment variable**, and it is sent only to the
  host it was stored for. No `--token` flag, ever.
- **The seen marks advance only when stdout is a terminal**; a listing,
  `antler status` and the terminal browser never advance one.
- **A command addresses a role, never a host.** No organisation's value (a
  host, a project key, a repository, a credential name) in Go source or test
  goldens; organisations live in profiles, which are configuration and never
  embedded. The boundary test enforces it.
- **`pkg/` is the public Go API**: it imports nothing internal outside its
  allowlist, builds for iOS, and holds no write gate.
- **A repository's own files are untrusted input**: a committed
  `.antler/project.json` or marker may not name hosts, credentials or trust.
- **One HTTP path**: an HTML answer to a JSON call is an error, downloads are
  written to `.part` and renamed, a redirect to another host drops every
  credential, and rate limits are per host.
- **Custom fields resolve by name**, never by a hardcoded id.
- **Server text cannot drive the terminal**: all output goes through
  `render.Guard`.
- **Bookkeeping never fails a read**, and the cache holds only what can be
  fetched again.
- **A capability not every host has is refused by name**, never approximated.
- **The terminal browser calls the same adapters** as the commands; it is
  never a second implementation.

## Keeping the docs in sync

A change in behaviour is usually written down in more than one place, for
different readers:

| File | Reader |
|---|---|
| `docs/antler.md` | people: the command reference |
| `docs/getting-started.md` | people: the first read, one workspace through `antler setup` |
| `docs/configuration.md` | people: profiles, resolution rules, packs |
| `docs/antler-tui.md` | people: the terminal browser |
| `skills/antler/` | Claude Code: `SKILL.md`, when to use antler and its guardrails; `references/`, one subject each, read on demand |
| `AGENTS.md` | other agent harnesses: the same, harness-neutral |
| `README.md` | setup and layout |
| `CHANGELOG.md` | programs reading `--json`: **every** `--json`/`--json-raw` shape change, additive ones included |

- **Help output is a golden** (`tests/fixtures/help/`). Regenerate it with
  `go test ./internal/cli/ -run TestEveryHelpMatchesItsGolden -update` and read
  the diff: a golden change is a specification change.
- **A new write command** is named in full in the write lists of both
  `skills/antler/SKILL.md` and `AGENTS.md`; the suite counts them.
- **A version bump** edits `internal/version.Number` and
  `.claude-plugin/plugin.json` together. The Nix package reads the number from
  the Go source, so it needs no edit.
- **A dependency change** (`go.sum`) takes a new `vendorHash` in
  `nix/package.nix`, which only a Nix build can compute: set `lib.fakeHash`,
  build, and copy the hash the mismatch reports. `tests/test_nix_package.py`
  fails until it is taken, and says so.

## Tests

Write the test first and watch it fail for the reason you expect; a test that
passed on its first run has not shown it can catch anything. A test that runs a
command through `Execute` points `ANTLER_CACHE`, `ANTLER_STATE` and
`ANTLER_CONFIG` at `t.TempDir()`, so it never reads or writes the machine's own.

## Commits

A commit subject reads as a sentence describing the change, with no type
prefix:

```
Refuse a redirected write instead of reporting it sent
Add pr edit, and stop a description PUT from clearing reviewers
```

A code comment explains *why* a non-obvious rule exists, not what the next
line does.

Never commit a configuration file, a token, or text copied from a ticket, a
pull request or a wiki page: `.gitignore` already keeps `config/*/config.json`,
`*.pat` and `.env` out.

## Licence

Antler is licensed under the [Apache License, Version 2.0](LICENSE). A
contribution you submit is licensed under the same terms (section 5 of the
licence); there is no contributor licence agreement to sign.
