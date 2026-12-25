# Antler

**Your tickets, pull requests and wiki pages, from the terminal.**

Antler is one command, `antler`, that reads and writes across the tools a
software team lives in — Jira, Bitbucket, Confluence, GitLab, GitHub and
Jenkins — on Data Center, Cloud or SaaS. It comes with a keyboard-driven
terminal browser, and with skills and a safety guard that let a coding agent
such as Claude Code use it for you without ever writing to a shared server
behind your back.

![Claude Code using antler: asked what is on your plate, it lists your open issues; asked to comment on one, it queues the comment, and when you deny it nothing is posted](docs/media/claude-walk.gif)

```sh
antler status                 # where everything stands: my issues, my PRs, what waits on me
antler log                    # what changed since I last looked
antler issue PROJ-123         # read a ticket, with its description and fields
antler pr list                # open pull requests across my repositories
antler pr diff 42 --full      # a pull request's diff
antler pr approve 42          # asks before it sends anything
antler tui                    # browse all of it in a terminal UI
```

---

## Contents

- [What it can talk to](#what-it-can-talk-to) ([support tiers](#support-tiers))
- [Install](#install)
- [Quick start](#quick-start): [Atlassian Data Center](#jira-confluence-and-bitbucket-data-center), [Atlassian Cloud](#jira-and-confluence-cloud), [GitHub](#github), [GitLab](#gitlab), [Jenkins](#jenkins)
- [Everyday use](#everyday-use)
- [The terminal browser](#the-terminal-browser)
- [Using it with a coding agent](#using-it-with-a-coding-agent)
- [Safety: how writes work](#safety-how-writes-work)
- [Where things live](#where-things-live)
- [Developing Antler](#developing-antler)
- [Repository layout](#repository-layout)
- [Licence](#licence)

---

## What it can talk to

Antler thinks in four **roles** — `issues`, `code`, `wiki` and `ci` — and an
*organisation* says which server fills each one. Commands address a role, never
a host, so `antler pr list` works the same whether your code lives on
Bitbucket, GitLab or GitHub.

| Server | Issues | Code (pull requests) | Wiki | CI (builds; rebuild, run and abort) |
|---|:-:|:-:|:-:|:-:|
| Jira Data Center | ✅ | | | |
| Jira Cloud | ✅ | | | |
| Bitbucket Data Center | | ✅ | | |
| Confluence Data Center / Cloud | | | ✅ | |
| GitLab | ✅ | ✅ | ✅ | |
| GitHub | ✅ | ✅ | | ✅ |
| Jenkins | | | | ✅ |

CI on GitHub means GitHub Actions, as a second `github` source on the same host
pinned to `github-actions-saas-v3` (see [docs/configuration.md](docs/configuration.md#ci-on-github)).
`antler setup` offers it, as "GitHub Actions", only beside GitHub.

Every code host also answers whether a pull request is green: `antler pr checks`
reads the CI checks reported on its head commit through the code role, with no
`ci` role needed.

Where a server cannot do something — GitLab has no sprints, GitHub has no
votes — Antler refuses by name instead of guessing. The full list is in
[docs/antler.md](docs/antler.md).

### Support tiers

Not every server and platform has the same evidence behind it. **Supported**
is used every day against a real server, writes included, and covered by
answers recorded from one; **Beta** works against recorded or synthetic
answers and has been tried for real, but nobody relies on it daily, so expect
rough edges and say what you find; **Experimental** is built to a documented
shape that no real server has answered yet, or is young enough to change.

| Server | Tier | What the tier rests on |
|---|---|---|
| Jira Data Center | Supported | daily reads and writes against a company server; a replay corpus recorded from one |
| Bitbucket Data Center | Supported | daily reads and writes (create, edit, merge, comments) against a company server; recorded diffs and anchors |
| Confluence Data Center | Supported | daily reads in the same organisation; recorded pages, spaces and searches |
| Jenkins | Beta | builds and logs read from a company server and recorded; rebuild, run and abort only ever dry-run there; the log tail's paging unmeasured |
| Jira Cloud, Confluence Cloud | Beta | a synthetic corpus the terminal walk replays; spot checks against one Cloud site, not daily use; Confluence is read through the v1 REST API Cloud marks deprecated ([which calls](docs/antler.md#confluence-cloud-the-v1-rest-api)) |
| GitHub | Beta | antler's own repository's issues and pull requests go through it; every merge method and the repository listing for an account, an organisation and another user measured on github.com; its replay corpus is synthetic |
| GitLab | Beta | a synthetic gitlab.com corpus; the comment-anchor contract measured on gitlab.com; no daily use |
| GitHub Actions (`ci` on GitHub) | Beta | every read, re-run, dispatch (on a branch with `/` in its name too) and cancel measured against github.com in 2.39.0; no daily use |

GitHub Enterprise Server and Bitbucket Cloud are not supported: `antler setup`
names them and stops.

| Platform | Tier | What the tier rests on |
|---|---|---|
| macOS | Supported | where antler is used every day (Apple Silicon): the binary, installer, health check, hooks and plugin; the Intel build is the same source cross-compiled |
| Linux | Beta | CI runs the Go, Python and mod suites and the terminal walk on Ubuntu x86-64 on every push; nobody uses it daily; ARM is cross-compiled only |
| Windows | Unsupported | the binary builds; nobody has run it, and the installer, the health check and the hooks need a POSIX shell |

The orchestrator (`/antler-orchestrator`, the PR review that runs on a timer)
is **Experimental** — see [docs/orchestrator.md](docs/orchestrator.md).

## Install

`antler` itself is one binary, and the write guard is part of it. Homebrew, a
release archive and `go install` give you that binary; a checkout gives you
the binary plus the installer, the health check and the Claude Code plugin.
macOS is Supported and Linux Beta; on Windows the binary builds and is
unsupported (see [Support tiers](#support-tiers)).

**The first three routes start with the first public release**; until it is
published, build from source.

### Homebrew (macOS, Linux)

```sh
brew install bppdddqqqq/antler/antler
```

`brew upgrade antler` takes you to the next release. The formula installs the
prebuilt binary and the example profiles `antler setup` offers. The macOS
binary is not signed or notarized; Homebrew does not quarantine what it
downloads, so it runs as installed.

### A release archive

Every release on GitHub carries `antler_<version>_<os>_<arch>.tar.gz` for
macOS (`darwin`) and Linux, each on `arm64` and `amd64`, a Windows
`antler_<version>_windows_amd64.zip`, and a `SHA256SUMS` file over them.
Check the archive against it before unpacking:

```sh
version=X.Y.Z          # the release you want, without its v
target=darwin_arm64    # or darwin_amd64, linux_arm64, linux_amd64
base=https://github.com/bppdddqqqq/antler/releases/download/v$version
curl -fLO "$base/antler_${version}_${target}.tar.gz"
curl -fLO "$base/SHA256SUMS"
shasum -a 256 --ignore-missing -c SHA256SUMS    # Linux: sha256sum --ignore-missing -c SHA256SUMS
tar -xzf "antler_${version}_${target}.tar.gz"
```

Each archive holds one directory with the binary, `README.md`, `CHANGELOG.md`,
`LICENSE`, `NOTICE` and `examples/profiles/`, which is where `antler setup`'s *Start from an
example* looks: keep the directory whole and link the binary onto your `PATH`
(`ln -s "$PWD/antler_${version}_${target}/antler" ~/.local/bin/antler`).

On macOS, an archive downloaded **with a browser** is quarantined, and
Gatekeeper refuses the unsigned binary inside it. Once the checksum matches,
clear the flag:

```sh
xattr -d com.apple.quarantine "antler_${version}_${target}/antler"
```

`curl` and Homebrew set no quarantine, so they need no such step.

### `go install`

```sh
go install github.com/bppdddqqqq/antler/cmd/antler@latest
```

This needs Go 1.27 or newer, and puts `antler` in `$(go env GOPATH)/bin` (or
`$GOBIN`). It installs the binary alone, so `antler setup`'s *Start from an
example* finds no examples beside it; everything else works the same.

### Nix (Linux, Apple Silicon macOS)

The repository is a flake. Its package builds `antler` from source, with the
Go suite as its check, and installs the binary, its shell completions, the
example profiles `antler setup` offers, and the Claude Code plugin's tree in
`share/antler`:

```sh
nix profile install github:bppdddqqqq/antler/vX.Y.Z
```

In a flake of your own, take `packages.<system>.default`, or
`overlays.default` for `pkgs.antler`:

```nix
inputs.antler.url = "github:bppdddqqqq/antler/vX.Y.Z";
inputs.antler.inputs.nixpkgs.follows = "nixpkgs";
```

`share/antler` is laid out as the repository is, so it is a marketplace root
for the plugin, and its `bin/antler` runs the package's own binary: the
plugin's MCP server and write guard find it even where `antler` is not on
`PATH`. This
is initial support: there is no NixOS or Home Manager module, and
configuration stays with `antler setup`, as on every other route.

### From source

What you need:

- **Go 1.27 or newer** to build from source (the `go` line in `go.mod`).
- **Python 3** for the health check (`doctor.sh`), the approval log (off unless
  you switch it on), the developer scripts under `dev/` and the Python test
  suite. `install.sh` reads Claude Code's settings with it too, and skips
  enabling organisation plugins without it. The write guard is part of the
  binary (`antler __guard`) and needs no Python: if no `antler` that answers
  it can be found, it blocks every agent call that mentions `antler` rather
  than letting one through unchecked.
- **Claude Code**, for the plugin, in a version that supports plugin modules:
  the write queue and the orchestrator are a mod (the `modules` key in
  `.claude-plugin/hooks.json`). The earliest such release is not recorded
  here, so check `claude --version`, which `./doctor.sh` also prints, against
  Claude Code's release notes.

```sh
git clone https://github.com/bppdddqqqq/antler.git ~/antler
cd ~/antler
./dev/build-go.sh        # builds bin/antler
./install.sh             # puts antler on your PATH, plus completions and skills
```

Make sure `~/.local/bin` is on your `PATH` (the installer warns if it is not):

```sh
export PATH="$HOME/.local/bin:$PATH"     # add to ~/.zshrc or ~/.bashrc
```

`./install.sh` is safe to re-run, and re-running it is how you pick up
changes after a `git pull`. It symlinks `bin/antler` into `~/.local/bin`, so
after a change to the Go source `./dev/build-go.sh` is all it takes; skills
are copied, so a skill edit needs another `./install.sh`. It links the write
guard into `~/.claude/hooks` but never edits Claude Code's `settings.json`,
so it does not arm it: it ends by saying what is active and how to arm the
guard — install the plugin ([below](#with-claude-code)), which also
brings the write queue, or wire the hook yourself with the entry it prints.

| Flag | Effect |
|---|---|
| `--dry-run` | show what would happen; change nothing |
| `--copy` | copy the binary instead of symlinking it |
| `--no-skills` | skip copying skills (use when the plugin provides them) |
| `--no-hooks` | skip linking the hooks (the write guard, the approval log) |
| `--no-completions`, `--shells bash,zsh` | skip completions, or limit them to some shells |
| `--force` | overwrite existing config files and installed profiles |
| `--uninstall` | remove what it installed, and undo the plugin and marketplace changes it made; configs and credentials are kept |

It replaces and removes only what is its own, and says what it leaves; its
record of what it did is `~/.local/share/antler/install-record`.
`./install.sh --help` is the authoritative list, the variables that move each
destination included. zsh needs the completion directory on `fpath`; the
installer prints the line if it is missing.

**A build of `master`, between releases.** Every CI run builds `antler` for
macOS (Apple Silicon and Intel), Linux (x86-64 and ARM) and Windows, the same
way a release does, and a run on `master` keeps each build as a downloadable
artifact for 30 days (the newest 20 runs'): open the repository's **Actions**
tab, pick a green run of the `go` workflow on `master`, and download
`antler_<version>_<os>_<arch>` from its *Artifacts* section. Each archive is
laid out like a release's and carries a `.sha256` file beside it. Unpack it,
put `antler` on your `PATH`, and run `antler setup`.

## Quick start

`antler setup` connects antler to your servers, in a real terminal, a
question at a time: which products you use, each one's address (paste what is
in your browser's address bar), and a token for each, typed with echo off. It
works out for itself whether a server is Atlassian Cloud or your company's
own, signs in with each token to check it before storing anything, offers
your Jira projects and repositories as a list to pick from, and ends with one
preview of every file it will write and one yes. Nothing is written before
that yes, and each token goes only into antler's encrypted vault, bound to the
one server you typed it for. [docs/getting-started.md](docs/getting-started.md)
walks through it, shows the profile it writes, and says how to check it.

A token can do only what it was granted: read access covers antler's reads,
and its writes — a comment, an approval, a merge — need a token allowed to
make them. Where to make one is below for each host, and `antler setup` names
the page again when it asks.

### Jira, Confluence and Bitbucket Data Center

You need each server's address and a **personal access token** from each:
on Jira and on Confluence, your profile menu > *Personal Access Tokens*; on
Bitbucket, `https://<your bitbucket>/plugins/servlet/access-tokens/manage`.
A company's own server may be reachable only from its network.

What each token may do is the vendor's rule, not antler's (and not measured
here). A Jira or Confluence personal access token carries your account's own
rights. A Bitbucket HTTP access token carries the project and repository
permission chosen when it is made: read is enough for antler's reads, and a
write antler makes needs a permission that allows it.

```sh
antler setup      # choose 1 2 6 (Jira, Confluence, Bitbucket), paste each address, then each token
```

It finds each to be your own server, offers your Jira projects to pick from,
and asks for your Bitbucket repositories as `PROJECT/slug`. Then:

```sh
antler mine           # your open Jira issues
antler pr list        # open pull requests in those repositories
antler spaces         # the Confluence spaces you can read
```

### Jira and Confluence Cloud

You need your site's address (`your-site.atlassian.net`), the email of your
Atlassian account, and an **API token**, made on the account rather than the
site, at
[id.atlassian.com/manage-profile/security/api-tokens](https://id.atlassian.com/manage-profile/security/api-tokens).
One token serves Jira and Confluence on the same site.

```sh
antler setup      # choose 1 (Jira), paste the site's address, then your email and the token
```

When Confluence answers on the same site, it offers to add it. Then:

```sh
antler mine           # your open Jira issues
antler spaces         # the Confluence spaces you can read
```

### GitHub

You need a token from
[github.com/settings/tokens](https://github.com/settings/tokens). A
fine-grained token has to list each repository and grant it **Issues** and
**Pull requests**: read, which is what antler names when GitHub answers 404
for a repository the token cannot see, and write for the writes you will
make.

```sh
antler setup      # choose 3 (GitHub); no address to give; paste the token, then pick repositories by number
```

Then:

```sh
antler pr list        # open pull requests in those repositories
antler mine           # issues assigned to you there
```

Both read the repositories you picked: skip them, and `antler setup edit
<name> --repo owner/name` (repeatable) sets them later. GitHub Enterprise Server is not
supported.

### GitLab

You need a **personal access token** from
`https://<your gitlab>/-/user_settings/personal_access_tokens` (on gitlab.com,
[gitlab.com/-/user_settings/personal_access_tokens](https://gitlab.com/-/user_settings/personal_access_tokens)).
Its scopes are chosen when it is made, by GitLab's rules: `read_api` for
antler's reads, `api` for its writes.

```sh
antler setup      # choose 4 (gitlab.com), or 5 and paste your GitLab's address; then the token, and your projects as group/project
```

Then:

```sh
antler mine           # issues assigned to you in those projects
antler pr list        # their open merge requests
```

### Jenkins

Choose Jenkins at "What runs your builds?" in `antler setup` (or give
`antler setup add <name> --jenkins <address> --jenkins-folder <folder>`). Setup
recognises a Jenkins at the address without signing in, then asks for your
**user id**, shown at `https://<your jenkins>/me/`, and an **API token** from
`https://<your jenkins>/me/security`, which carries your Jenkins user's own
rights (Jenkins' rule). It signs in with the token before storing it, then
offers the folders at the server's root by number, or asks you to type their
names when it cannot list them; those are the folders `antler ci jobs` lists.

```sh
antler ci jobs        # the jobs in those folders, with their state and last build
```

One thing stays a hand edit: `jenkins.repos`, how a pull request is joined to
its builds. Setup never asks for it, and keeps what you wrote there whenever it
rewrites the profile (`antler profile list` says where the profile is):

```jsonc
"defaults": {
  "jenkins": {
    "repos": {
      "repo-one": {
        "branches":     "team-folder/repo-one.commit.check",
        "pullRequests": "team-folder/repo-one.pullrequests"
      }
    }
  }
}
```

Its shape, and CI through GitHub Actions instead, are in
[docs/configuration.md](docs/configuration.md#the-ci-role-and-the-jenkins-section).

### Check it, and more than one

```sh
antler whoami        # every credential against its server, and the active configuration
antler context       # which organisation resolved, and why
./doctor.sh          # from a checkout: the whole install (add --offline to skip the host probes)
```

The first workspace becomes your default. With more than one, say which is
yours once (`antler setup default <name>`) or per command (`antler --for
<name> …`). Run `antler setup` again for a menu: add a workspace, start from
one of the example profiles in `examples/profiles/`, import a profile file,
edit, delete, make one the default, or test a sign-in. A team's organisation
can also arrive as a profile (`antler profile import <file>`) or a **pack**
(`antler pack add <url>`); see [docs/configuration.md](docs/configuration.md#packs).

Tokens never go on the command line or into your shell history, and no
command takes one as an argument.

## Everyday use

**Across everything**

```sh
antler status                  # one overview of every role
antler status --waiting        # …and who each pull request is waiting on
antler log                     # what changed since you last looked
antler show <ref>              # any entity by reference: an issue, a PR, a page
```

**Issues**

```sh
antler mine                            # assigned to me
antler issues --sprint                 # the open sprint in the configured project
antler issue PROJ-123                  # one issue
antler issue PROJ-123 --pr             # ids of the pull requests linked to it
antler issue comments PROJ-123
antler issue transition PROJ-123       # list where it can move
```

**Pull requests**

```sh
antler pr list                         # open PRs across your repositories
antler pr 42                           # one PR: reviewers, approvals, mergeability
antler pr 42 --issue                   # the issue key its branch or title names
antler pr diff 42 --file src/app.ts    # one file's diff, with line numbers
antler pr comments 42                  # review threads
antler pr comment 42 -f src/app.ts -l 17 -m "Off by one?"
```

**Wiki**

```sh
antler spaces
antler page --title "Release checklist"
antler cql 'space = DOCS and text ~ "deploy"'
```

Every read takes `--json` for a stable, normalised document that scripts and
agents can parse. Every command has `--help`, and tab completion works in
bash, zsh and fish. The complete reference is [docs/antler.md](docs/antler.md).

## The terminal browser

```sh
antler tui
antler tui --read-only       # look, but never write
```

A full-screen browser over your issues, pull requests, branches, builds and
wiki, with a dashboard of the sections you choose, live diffs, and threaded
review comments. From inside it you can comment on a line or a range,
approve, merge, decline, create and edit pull requests, create an issue, and
assign one to yourself. Every write shows you the exact request first and
waits for your confirmation.

It shows whatever your organisation fills: Jira alone is enough, and a code
host with no repository configured yet starts too, its pull-request menu
showing the `antler config set` command that adds one.

Keys, views, and how to try it against recorded answers with no server:
[docs/antler-tui.md](docs/antler-tui.md).

## Using it with a coding agent

Antler was built to be driven by agents as much as by people.

### With Claude Code

Antler is also a Claude Code plugin. It brings the skills, an MCP server with
every read command, the write guard already armed, and the write queue. From
a checkout:

```sh
./dev/build-go.sh                       # build first: the plugin copies bin/ as it is on disk
./install.sh --no-skills                # tools and completions; the skills come from the plugin
claude plugin marketplace add ~/antler
claude plugin install antler
```

The plugin is a copy made at install time, so after you pull changes run
`claude plugin update antler`.

**The plugin needs an `antler` of its own version.** Its MCP server, its write
queue and its write guard look in the same order — `$ANTLER_WRITE_GUARD_BIN`
if you set it, then the `antler` on your `PATH` (from any route above), then
the plugin's own `bin/antler`, which only a plugin installed from a checkout
has, since `bin/` is not in git — but do not take the same one: the MCP
server runs the first that is there, while the write guard and the queue pass
over one too old to answer `antler __guard`. An old `antler` on your `PATH`
ahead of a current one therefore serves the MCP tools while the guard judges
with the other; `./doctor.sh` blocks on that while the guard is armed. When
none is there, or the one found is not the plugin's version, the plugin says
so once per plugin version at the start of a session, with what it found and
the command that installs the matching one -- or, when the one found is newer
than the plugin, the plugin update that brings the plugin level (`claude
plugin marketplace update antler && claude plugin update antler`); it never
downloads anything itself. `./doctor.sh` reports the same.

### What it gives an agent

- **Skills.** `skills/antler/` teaches an agent when to reach for Antler and
  how to use it safely. Two process skills cover reviewing a pull request and
  responding to a review.
- **Other harnesses** — Codex, Cursor, Copilot, Gemini, Aider — read
  [AGENTS.md](AGENTS.md), the same guidance without Claude Code's tools.
- **MCP.** `antler mcp` serves every *read* command as an MCP tool over stdio.
  The plugin declares it for you. Writes are deliberately not exposed over MCP.
- **The write guard.** A `PreToolUse` hook that asks you before an agent runs
  any Antler command that writes. In the other direction it approves, with no
  prompt, a command line it can prove writes nothing: an `antler` read or
  query, `--help` or `--dry-run`, piped through `jq`, `head`, `tail`, `grep` or
  `wc` at most. Anything else on the line leaves the decision to Claude Code's
  own prompt.
- **The write queue.** In an interactive session, an agent's writes wait for
  you in one queue instead of a chat question, named on a strip above the
  prompt; you decide by typing (`/antler-approve 1 2`, `/antler-deny 3
  reason`) or in the `/antler-queue` list, or let them go by themselves when
  the agent's turn ends (`/antler-auto-approve on`, judged by auto mode's
  classifier) — see
  [docs/write-queue.md](docs/write-queue.md).
- **PR review.** The orchestrator, which is experimental and off until
  `/antler-orchestrator on`: one session that reviews the pull requests
  waiting on you and queues each review for you to approve, strike or
  dismiss — see [docs/orchestrator.md](docs/orchestrator.md).
- **Organisation skills.** One organisation's own facts — hosts, project keys,
  conventions — live in `plugins/org-<name>/` or in a pack. The installer
  enables them only inside that organisation's own clones, never globally.

> **Never let an agent run `antler tui`.** It waits for keystrokes that never
> come, so it hangs the agent, and the process left hanging is one that can
> write to pull requests. Nor bare `antler setup`: it asks questions, and
> refuses without a terminal. An agent sets antler up with the flag commands
> instead (`antler setup detect`, `setup add --dry-run`), and the person types
> the token themselves; see "Setting antler up for someone" in
> [AGENTS.md](AGENTS.md).

## Safety: how writes work

Reading is always safe. Writing to a shared server is protected three ways:

1. **It asks first.** Every write shows what it is about to do and waits for a
   `y`. Pass `--yes` to skip the question in your own scripts.
2. **No terminal, no write.** Without a terminal and without `--yes`, a write
   refuses outright. That is what stops an unattended agent from changing
   anything.
3. **`--dry-run`** prints the exact request and sends nothing.

On top of that, the write guard asks you before an agent's `--yes` write goes
out, and `antler __write-commands` lists exactly which commands write and how
far each one reaches.

## Where things live

- **Tokens** live in an encrypted vault, `~/.config/antler/credentials.enc`
  (AES-256-GCM, mode 0600), each bound to the one host it was stored for. Its
  key is the only thing Antler stores in your OS credential store: the macOS
  Keychain, Secret Service on Linux, or Credential Manager on Windows. Tokens
  are written in plain text only when you ask with `antler context --export`,
  and are never passed as arguments, never printed and never logged, and no environment variable can hold one. Manage them
  with `antler auth list`, `test`, `add` and `remove`, and move them to a new
  machine with `antler auth export` and `antler auth import`.
- **Settings, profiles, packs and project configs** are under
  `~/.config/antler/`: `config.json`, `profiles/`, `packs/<name>/`,
  `projects/`. `antler config` shows the effective settings, and `antler
  context` why they resolved that way; see
  [docs/configuration.md](docs/configuration.md).
- **State** — the seen marks behind `antler log`, the clones you pinned,
  drafts the browser kept, a queued write's file copies, and the approval log
  when you turn it on (`antler config set approvalLog true`) — is under
  `~/.local/state/antler/`, and **the cache**, which can always be fetched
  again, under `~/.cache/antler/`. [docs/antler.md](docs/antler.md#notifications)
  lists each file.
- **Downloaded attachments** go to `antler-attachments-<uid>/` in the system
  temp directory and nowhere else: there is no flag to choose another, so
  ticket content cannot slip into a commit.
- **Clone markers.** `antler --for <project-or-org> context --init` writes a
  `.antler.json` at a clone's root, kept out of git through the clone's local
  exclude file rather than `.gitignore`; `antler context --clear` removes it.

Every location honours the XDG variables, and `ANTLER_CONFIG`, `ANTLER_STATE`
and `ANTLER_CACHE` override them.

## Developing Antler

```sh
go test ./... && go vet ./...       # the whole suite: no network, no terminal, no VPN
./dev/build-go.sh                   # bin/antler
python3 -m unittest discover -s tests -t tests    # the installer, doctor and hook suite
python3 dev/tui-walk.py --bin "$PWD/bin/antler" --keep   # the TUI against canned data; --keep says where, to browse it by hand (docs/antler-tui.md)
./install.sh --dry-run && ./doctor.sh --offline --dev
```

`./doctor.sh` on its own is the user's health check: the install, whether the
`antler` the write guard asks answers it, the profiles, the credentials and
whether each host answers. Its last line counts the warnings that block real
calls apart from the rest, and says where they are. `--dev` adds what only
somebody working on antler can act on: the people roster that keeps
colleagues' logins out of this repository, a tool linked into a linked
worktree or another checkout, the checkout's `profiles/` against the
installed copies, the committed completions against the binary, and the
contract each source declares.

CI runs on every push, and on a pull request from a fork (one from this
repository's own branches is covered by its push run): the Go suite with
`gofmt` and `go vet`, the iOS build of `pkg/`, the Python suite, the suite
with no organisation in the tree, the mod's TypeScript suite (`claude plugin
validate` and `claude plugin test .`), and the pseudo-terminal walk on all
four corpora. It then cross-compiles for five platforms with `dev/dist.sh`,
and keeps master's builds as artifacts. A pushed `v*` tag runs the release
workflow, which builds the same five archives and publishes them with their
checksums, the Homebrew formula and the version's changelog section; the
steps around it are in [docs/releasing.md](docs/releasing.md).

[CONTRIBUTING.md](CONTRIBUTING.md) has the gate, the rails and the commit
style in short; a security problem goes through [SECURITY.md](SECURITY.md),
never a public issue.

Read [CLAUDE.md](CLAUDE.md) before changing anything. It explains the rails
the code keeps: the write gate, the seen-mark rules, rate limiting, and the
boundary test that keeps organisation-specific values out of the Go source.
Organisation-specific values belong in a profile, installed where antler reads
it, never in this repository — and the binary never embeds one.
`./dev/check-public-tree.sh` runs the suites with no organisation in the tree
and then scans every file for the values your installed profiles declare.

## Repository layout

```
├── cmd/antler, internal/      the Go sources of the command line
├── pkg/                       the public Go API (transport, config, forge, tracker,
│                              wiki, client, markup, jsonorder); builds for iOS, holds no gate
├── bin/antler                 the built binary (gitignored; ./dev/build-go.sh)
├── install.sh, doctor.sh      installer and health check
├── dev/                       build, release and checking scripts; path-classes.txt
│                              says which paths are public; demo/ records the
│                              README's GIF
├── setup-tokens.sh            shim for `antler auth setup`
├── skills/                    agent skills: the tool and the review process
├── plugins/org-<name>/        one organisation's own skills, enabled per clone (a
│                              fork's overlay: dev/path-classes.txt; Antler ships none)
├── hooks/antler-write-guard   asks before an agent's write (a sh front for
│                              `antler __guard`, the guard in the binary)
├── hooks/antler-approval-log  logs each Bash prompt a person approved (off until
│                              approvalLog is set; local only)
├── mod/                       the Claude Code mod: the write queue and PR review
├── completions/               bash, zsh and fish completion scripts (generated)
├── config/antler/             the config file the installer seeds
├── examples/profiles/         starting-point profiles for `antler setup`'s menu or
│                              `profile import`: GitHub, gitlab.com, Atlassian
│                              Cloud, Data Center (also packed in release archives)
├── .claude-plugin/            plugin, marketplace, hook and MCP manifests, and
│                              antler-mcp, which starts the MCP server
├── docs/                      getting started, command reference, TUI guide,
│                              configuration; architecture/ holds the design reasoning
├── tests/                     golden corpus and the write guard's suite
├── AGENTS.md                  instructions for non-Claude agent harnesses
├── CLAUDE.md                  the rules for changing the code (reasons in docs/architecture/)
├── CONTRIBUTING.md            the gate, the rails and the commit style, in short
├── SECURITY.md                how to report a vulnerability privately, and what is in scope
├── .github/                   CI and release workflows, issue and pull request templates
└── LICENSE, NOTICE            Apache-2.0, and the attributions it asks to be kept
```

## Licence

Antler is licensed under the [Apache License, Version 2.0](LICENSE). `NOTICE`
holds the attributions a copy or a derivative has to keep.
