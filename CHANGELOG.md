# Changelog

What changed between versions, written for whoever reads antler's output with
a program. **A change to what `--json` or `--json-raw` emits is called out under
its own heading in every entry**, because a consumer reading a field that moved
does not fail: it reads nothing, and carries on (#221).

`--json` documents do not carry a version. A consumer that depends on a shape
should check `antler --version` -- the first line, `antler <x.y.z> (...)` --
against this file, rather than infer the shape from the document.

`--json-raw` is the server's own payload, or the document a command assembled
from several (see `docs/antler.md`), and changes only when a command's requests
do.

## Unreleased

## 2.37.0

### The write queue tells the agent less

**No `--json` shape change.** The plugin's queue (`mod/`) changes what it tells
the agent and when; the binary is unchanged.

- **A round that needs nothing does not start a turn.** When every write of a
  round was sent and the agent did not ask to be woken, the outcome is a
  `user` row (`antler.outcome`) that rides the agent's next request, and a
  `system` row (`antler.decided`) the person sees as the card. A failure
  (a timed-out send included), a denial or a chain that stopped short is
  still sent at once as an `[antler-queue]` message, which now enters the
  agent's running turn when there is one. An engine that will not take the
  append gets the message as before.
- **`then`.** Every write tool and `request_writes` take an optional `then`:
  one line (200 characters at most) saying what the agent will do once the
  write is sent. A sent outcome with `then` wakes the agent and quotes it. A
  subagent's `then` is ignored; a Bash-line write cannot carry one.
- **A quiet round is held together** while the agent's own writes still wait
  for the person, for two minutes at most.
- **Upgrading mid-session.** A write queued before the upgrade was answered
  that its outcome would arrive as an `[antler-queue]` message; once sent, with
  no `then` (it could carry none), its outcome may arrive quiet instead, with
  the agent's next request.
- **Shorter texts.** The `QUEUED` answer keeps its first line and drops the
  `Command:` line and the dry run's copies of the body (cut at 12 lines); the
  outcome message is one line per write, its short command and `→` antler's
  result line (`posted comment #55`: the first line after its `--yes given;
  sent.`, never the confirmation summary it prints first), and no longer tells
  the agent to verify what was sent. The person's card shows the same line.
  The skill and `docs/write-queue.md` say the same.

## 2.36.0

### The guard: only the bare word `antler` produces its own completion script

**No `--json` shape change.** The completion setup line -- `source <(antler
completion zsh)`, `eval "$(antler completion bash)"`, `antler completion bash
| sh` -- still gets no decision. The same line with the producer spelled any
other way -- a path (`./antler`, `/opt/x/antler`), another case, `antler.exe`
-- is now asked about, where it got none: a path is whatever binary sits
there, and nothing says what script it prints. For such a line `antler __guard
--list-writes` answers `"unreadable": true` where it answered `false`.

### Removed: the name `atl`

Antler was called `atl` before its first release, and until now an install
from then kept working because every old name was read as a fallback. None of
them is read any more. **No `--json` shape change**; `antler __write-commands`
loses the alias paths `notif` gave `log`'s verbs (below).

- **Environment variables**: only `ANTLER_<NAME>` is read. `ATL_<NAME>` --
  `ATL_CONFIG`, `ATL_STATE`, `ATL_CACHE`, `ATL_PEOPLE`, `ATL_HTTP_REPLAY` and
  the rest -- names nothing; rename an export to its `ANTLER_` spelling.
- **Installer overrides**: `install.sh` and `doctor.sh` read only
  `ANTLER_BIN_DIR`, `ANTLER_SKILLS_DIR`, `ANTLER_HOOKS_DIR`,
  `ANTLER_BASH_COMP_DIR`, `ANTLER_ZSH_COMP_DIR`, `ANTLER_FISH_COMP_DIR` and
  `ANTLER_SHELLS`; the `DBT_` spelling of each is no longer read.
- **Directories**: configuration (`config.json`, `profiles/`, `projects/`,
  `packs/`, the vault, `people.local`) is read only under
  `~/.config/antler/`, and the seen file only under `~/.local/state/antler/`
  (or the XDG equivalents). An `atl/` directory beside them is not read, and
  `install.sh` seeds `antler/config.json` beside one. Move an `atl/`
  directory across while the `antler/` one does not exist yet: `mv ~/.config/atl
  ~/.config/antler`, `mv ~/.local/state/atl ~/.local/state/antler`.
- **The per-clone pin** is `.antler.json` only: a `.atl.json` selects
  nothing, `context --clear` leaves it, and `doctor.sh`'s trace check no
  longer looks for one. Rename one with `mv .atl.json .antler.json`, then
  run `antler context --init` in the clone so the new name is excluded and
  the clone recorded.
- **The vault key** is read only as `antler-vault-key` in the OS credential
  store. A key only under `atl-vault-key` is no longer copied forward, so the
  vault refuses to open, naming `antler-vault-key` and saying that a key
  stored by a build from before antler was named is not read, and nothing is
  written over it. Every build since the rename copied the key forward on its first
  read, so a machine that has run one since needs nothing; on macOS,
  `security find-generic-password -s antler-vault-key >/dev/null && echo present`
  says whether it is there without printing it. The vault file's magic,
  `atlvlt`, stays: it identifies the format every existing vault is written
  in.
- **The write guard** reads `antler` alone. `atl` and `atl-py` are other
  programs to it now -- a line running one gets no decision, the same as any
  command that is not antler, and the front no longer blocks one when no
  guard answers -- and `ATL_WRITE_GUARD_BIN` names no binary. A line that
  only mentions Atlassian no longer takes the full reading either.
- **`install.sh` and `doctor.sh`** no longer look for what an install under
  the old name left: the `atl` link, the `atl-write-guard` hook (nor
  repoint it while `settings.json` still runs it), the `atl` completions and
  skill, the skills manifest and Claude Code marketplace named after the
  repository, or the plugin installed under that name. `doctor.sh --dev`'s
  "Left over from atl" section is gone, `install.sh` links a `bin/atl` like
  any other file there -- with a warning, as for any file in `bin/` that is
  not `antler`, since the write guard gives such a program no decision --
  and `dev/build-go.sh` no longer deletes one. Remove such leftovers by hand;
  `antler pack add` no longer reserves the old marketplace name, and the
  exported constant that named it, `pkg/config.LegacyMarketplace`, is removed
  from the public API.
- **`notif`**, `log`'s name before it was `log`, is no longer an alias:
  `antler notif` (and `antler notif watch` and the rest) is an unknown
  command. The root help lists `log` alone, and `antler log`'s closing hint
  reads `mark seen with:  antler log --seen`. In `antler __write-commands`,
  `log watch`, `log unwatch`, `log ping` and `log unping` carry
  `"aliasPaths": []` where they carried `[["notif", "<verb>"]]`; the field
  stays, empty for every command. The retired flat names (`notif-watch`,
  `notif-ping` and the rest) still resolve, and the `notif` section of
  `config.json` (`notif.staleHours`) keeps its name.
- README's "Upgrading from `atl`" and `docs/antler.md`'s "Migrating from atl"
  are gone with them.

## 2.35.0

### `whoami` exits non-zero when a row failed

**Exit code change; no `--json` shape change.** `antler whoami` -- text and
`--json` alike -- still prints every row, and then exits `1` when any row is
`FAIL`, or `3` when a failed row could not reach its host, where it exited
`0`. A last stderr line names the failed roles (`antler: 1 of 2 roles could
not be checked: issues; the error is above`). One source filling several
roles is asked once, so one failure is printed once, not once per role.

Where a program finds the rows of a failed run, by route:

- **The command line**: stdout holds the whole document, every row; only the
  exit code is new. A script that reads stdout finds them; one that stops on
  a non-zero exit (`set -e`, `&&`) now stops there.
- **The MCP tool `antler_whoami`** -- and every other MCP tool that exits
  non-zero after printing its answer -- **returns that answer as its first
  content block**, as on success, then what the command said on stderr
  (`antler also said (stderr): …`), then `antler exited <code>; the first
  block is what it printed before it failed`, with `isError` set. A tool that
  failed without printing anything still returns its stderr alone. (In
  2.34.0 any tool that exited non-zero returned its stderr alone; with the
  exit code above, `antler_whoami` would have lost every row, login and the
  active configuration over one failed role.)
- **The plugin's review routine** (the mod's `antlerJsonWithPartial`) reads
  the document a failed run printed and uses its code row's login when that
  row is `OK`; it fails only when the code row itself failed.

### `auth add` refuses a credential key two hosts name

**Exit code change; no `--json` shape change.** A credential key that one
source names at one host and another source at another -- refused when a
profile is installed, only a warning when one arrives by
`$ANTLER_PROFILE_PATH` or a hand-copied file -- cannot be shared: a token is
sent only to the host it is stored for. `antler auth add` of either source
said the credential was shared and stored it for one of the two hosts, taking
it from the source at the other, whose every read was then refused. It now
exits `1` naming both hosts, stores nothing, and says to give one of them a
key of its own. `auth setup`'s header for such a key says the source at the
other host cannot use it (`other-wiki, at another host (other.example.net),
cannot use it`) instead of naming it among the sources that share it.

### `pr diff` and inline comments read every page of a GitHub or GitLab diff

**`--json` shape change, additive: `pr diff --json` carries `totalFiles`**,
GitHub's or GitLab's own count of the pull request's changed files, when
`files` does not hold them all; it is absent otherwise. **Value change:**
GitHub's file list and GitLab's merge request diffs are read page after page
-- up to 3,000 files, thirty pages of a hundred -- where only the first page
was, so `files` holds a large pull request's files past the first hundred,
and `truncated` is true only when the list is still cut where the walk stops
(GitHub lists no more than 3,000 files of a pull request; GitLab still naming
a next page after thirty) or the byte cap cut it. `pr diff --file` finds a
file on a later page, and its `truncated` speaks for that file alone, where
it was true whenever the first page had a next one. `pr comment --file`
anchors to a file past the first hundred instead of refusing it as not in the
diff; refused for a file in no page, the list it prints is called partial only
when it was.

### The write guard reads text fed to a shell

**`--list-writes` value change, no shape change.** A line that feeds a shell
text it runs as its script -- a here-string (`bash <<<'antler pr merge 1
--yes'`), a pipe into a shell reading its script from stdin (`echo '…' | sh`,
`printf '%s\n' '…' | bash -s`), or `source`, `.` or a shell given a process
substitution (`source <(echo '…')`) -- lists the write in that text where it
listed none, when the line spells the text out (an echo or printf of plain
words, a here-string with no expansion), and the hook asks about it where it
gave no decision, as if it had a terminal. When the text cannot be read -- an
expansion in it, or a command or file that produces it -- and what produces
it names antler (`antler pr diff 1 | sh`, `source <(antler …)`), the line is
`"unreadable": true` and the hook asks. A read fed to a shell (`echo 'antler
mine' | sh`) still gets no decision and is never approved.

More spellings of the same are read: a wrapper or shell by its path or in
any case (`| /usr/bin/env bash`, `| BASH`), behind `busybox`, csh, tcsh, ash,
mksh and yash; `|&`; `bash 0<<<'…'`; `sh < <(…)`; output written into
`>(sh)`; `/proc/self/fd/0`; an expansion as the receiving command (`| $SHELL`);
and a shell whose `-c` string runs one that reads the stdin it inherits (`|
sh -c 'cat | sh'`). Text the line does not spell out is asked about when
anything on the line names antler, not only what stands before the shell
(`x='antler pr merge 1 --yes'; bash <<<"$x"`). And a command substitution
whose output the shell runs as a command line -- `eval "$(…)"`, `sh -c
"$(…)"`, `$(…)` as the command -- is `"unreadable": true` and asked about when
its text names antler as a program (`eval "$(echo 'antler pr merge 1
--yes')"`), where it got no decision. The one producer read as safe is
antler's own completion script: `source <(antler completion zsh)`, `. <(…)`,
`eval "$(antler completion bash)"` and `antler completion bash | sh` get no
decision, as in 2.34.0; `antler completion` with anything more beside it is
read as any other producer.

### The queue: `queue_remove` and an outcome refuse a number two writes hold

**No `--json` shape change.** Should two writes ever hold one number (the
numbering hands none out twice), `queue_remove` takes back neither, answering
`#<n>: the number names more than one write in the queue, so neither was
removed`, where it removed the first it found; and an outcome is no longer
written back over every write holding the number. A send under it is told by
name instead -- not sent if it was approved, an outcome that may have gone
through if it was out -- and the other write is left as it was.

### `antler tui`: drafts and stale details

**No `--json` shape change.**

- **A create whose header the template refused keeps its text** before the
  editor reopens on it, as a planner refusal's does, so quitting that editor
  unchanged leaves a draft (`nothing written -- cancelled; the draft is kept
  for next time`) where it left nothing.
- **An older edit draft is kept beside the newer edit's text**, not replaced
  by it. Each draft of an `e` is kept against the title and description it
  was edited from (its file name ends with that base), so the one edited
  from the pull request as it stands is offered, and every older one is
  named under the scissors (`… is in <path> (1 older beside it)`) until you
  remove it.
- **`e` on a failed edit reads the pull request again first**, and reopens
  your text only while its title and description are still what you edited.
  If they changed meanwhile, the edit opens on them, your text kept and named
  as the older draft, where sending it again would have undone the change; if
  the read fails, nothing reopens. Where no draft could hold your text (no
  state directory, or the save failed) and the pull request cannot be
  checked, the editor still reopens on your text, as it always did, now
  saying under the scissors that sending it replaces a title and description
  nobody could check.
- **A pull request's detail kept from a refresh that failed is retried**
  once the failure is as old as the detail expiry (`tui.refetchMinutes`,
  else five minutes): once per window, measured from the failure, where it
  said `refresh failed …` until `r`. One a 429 refused still waits for `r`.

### Packaging: a pushed tag makes a release

**No `--json` shape change.** Nothing has been released this way yet; the
first public release will be.

- **A `v<x.y.z>` tag runs `.github/workflows/release.yml`.** It refuses a tag
  that is not `v` plus the number `antler --version` prints, whose version
  has no section in this file, or whose commit is not on `master`, and runs
  the suites the `go` workflow runs (gofmt, vet, Go, Python, the public tree),
  before anything is built. Otherwise it
  publishes a GitHub Release: `antler_<version>_<os>_<arch>.tar.gz` for macOS
  and Linux on arm64 and amd64, `antler_<version>_windows_amd64.zip`, a
  `SHA256SUMS` over them, a Homebrew formula (`antler.rb`), and this file's
  section for the version as the notes. `docs/releasing.md` is the checklist
  around it. Only `bppdddqqqq/antler` publishes: in any other repository the
  tag is checked and built, the release and the tap are skipped, and the run
  says that nothing was published.
- **The `go` workflow's archives are built the same way** (`dev/dist.sh`), so
  they are named `antler_<version>_<os>_<arch>` where they were
  `antler-<version>-<os>-<arch>`, and carry `CHANGELOG.md` beside `README.md`.
- **The README's install routes**: Homebrew (`brew install
  bppdddqqqq/antler/antler`), a release archive checked against `SHA256SUMS`,
  and `go install`, each from the first release on; building from source is
  unchanged.

### Packaging: the plugin finds its antler, and says when it cannot

**No `--json` shape change.**

- **The MCP server starts through `.claude-plugin/antler-mcp`**, which looks
  where the write guard looks -- `$ANTLER_WRITE_GUARD_BIN`, then `PATH`, then
  the plugin's own `bin/antler` -- and runs the first that is there, where
  `mcp.json` ran a bare `antler` from `PATH` alone. With none it exits 127
  saying what to install. The guard and the queue go on past one that cannot
  answer `antler __guard`, which the launcher does not ask: an `antler` on
  `PATH` too old for it serves the MCP tools while the guard judges with a
  later one, and `doctor.sh` blocks on that while the guard is armed.
- **At the start of a session the plugin says, once per plugin version, when
  it has no antler to run or the one it runs is another version**: a dim line
  in the transcript, never sent to the model, with what it found and the
  commands that install the matching one -- or, when the antler found is
  newer than the plugin, the plugin update that brings the plugin level
  (`claude plugin marketplace update antler && claude plugin update antler`),
  first. It never downloads anything.
- **The write guard's block, with no antler found at all, names the install
  routes** (Homebrew, a release archive, a checkout's `./dev/build-go.sh`)
  instead of saying to rebuild.
- **`doctor.sh` knows the plugin route**: "Agent skills" says once that the
  plugin brings them instead of warning per skill and sending a plugin user to
  `./install.sh`; "Claude Code plugin" names the antler the plugin runs and
  warns when it is another version, with the plugin update first when that
  antler is the newer (blocks when there is none); an antler on
  `PATH` that cannot answer `antler __guard` ahead of one that can blocks
  while the guard is armed; and a source still on an example's placeholder is
  said as that placeholder, with the command that sets its address, not as a
  missing token.
- **`install.sh` replaces or removes a hook or a completion only when its
  record says it placed what is there** -- the same link, or a copy with the
  same checksum -- or it links into the checkout. Somebody's own
  `antler-write-guard` or `_antler`, and a copy edited since, are said and
  kept; `--uninstall` from a worktree no longer takes another checkout's
  links unless the record says an install put them there.
- **`antler setup` offers the Claude Code plugin at its end only while the
  plugin is not installed** (read from Claude Code's `installed_plugins.json`,
  never by running `claude`).
- **The README states support tiers** -- Supported, Beta, Experimental -- per
  server and per platform, each with what it rests on.

## 2.34.0

### The orchestrator is safe to leave on, and says it is experimental

**No `--json` shape change.** The PR review orchestrator (`mod/review/`):

- **Its state is written whole.** Every file under
  `~/.local/state/antler/review/` is written beside its target and renamed
  over it, so no session reads one half written and a crash leaves none that
  later reads refuse. A read-modify-write that another session wrote under
  is made again on what that session wrote (three tries, then said).
- **The marker is a lock, where Claude Code gives it a version.** It is
  written only at the version it was read at, so a take-over, a heartbeat,
  an `off` and a session's end that cross cannot both land. That is not a
  promise that two sessions never both hold the role: a version can repeat
  after a plain write of as many bytes within one tick of the file system's
  clock, and where the engine gives no version the marker is written
  unconditionally, as before.
- **Cheaper defaults.** `reviewerModel` and `verifierModel` default to
  `inherit` (the session's own model) and both efforts to `default` (none
  named), where they were `opus` at `xhigh` and `opus` at `medium`. `status`
  says what a tick costs: two agents per pull request reviewed, each on its
  model at its effort.
- **`on` says it**, the first time on a machine: that PR review is
  experimental, runs `git fetch` in your clone (remote-tracking refs and
  `refs/pr-review/<id>`), and lets its agents read your Claude memory
  folders for that clone's project. `docs/orchestrator.md` opens with the same.

### The write queue decides only on a command the person typed

**No `--json` shape change.** The mod's typed decisions (`/antler-approve`,
`-approve-all`, `-deny`, `-deny-all`, `-strike`, `-dismiss`), `/antler-queue`,
`/antler-strip` and every `/antler-orchestrator` verb but `status` now read
where the run came from, as Claude Code stamps it, and act only on a run
stamped as the person's terminal (`composer`), Remote Control (`bridge`) or
the SDK host (`sdk`, the desktop app). A prompt the model scheduled
(`CronCreate`, `/loop`), another session's message, a plugin's submit, or a
run with no origin is answered `Not run: …` and changes nothing, with a toast.
Before this, a scheduled `/antler-approve-all` approved what waited.

That is not "only the person's own hand": keystrokes another process writes
into the session's terminal (`tmux send-keys`, a terminal relay) are stamped
`composer` too, and decide. The write guard now asks before any Bash line
that names one of the queue's commands runs, and the skill and `AGENTS.md`
tell agents never to type, send-keys or relay one. See `docs/write-queue.md`,
"Who decides".

- **A write's number is never handed out while anything still holds it.**
  The next number is one past the highest of the queue's counter, every
  write in the queue, every write card, and the highest this session has
  handed out, so a rewind or a `/clear` (each sets the counter back) cannot
  give a new write the number of one still waiting, sending or shown on a
  card: before this, after a rewind, `/antler-approve 2` typed off the new
  card sent the older write #2 as well. The counter is kept with the
  conversation only so that numbering goes on from where it stood after
  `--resume`. Should two writes ever hold one number, a decision, the send
  and a card refuse it by name (`#2 names more than one write in the queue`)
  rather than act on both.

### The write guard is in the binary: `antler __guard`

**No `--json` shape change.** `hooks/antler-write-guard` now runs `antler
__guard` (hidden, like `__write-commands`) where it ran a Python script, and
its answers -- the PreToolUse decision, and `--list-writes`' document -- are
the Python's byte for byte on every case the Python's tests held, but for the
decoder's own words inside the reason a payload that is not JSON is asked
with. Python is no longer needed for the guard.

**`--list-writes` value change, no shape change.** The guard now reads four
spellings it did not (H5): `antler.exe`, the name in any letter case, `$'antler'`,
and an antler fed its arguments by `xargs` or `parallel`. A line holding one of
the first three lists its write where it listed none; a line holding the last
is `"unreadable": true`. The hook asks about each where it gave no decision.

**`--list-writes` value change, no shape change: a line continuation is
joined.** A backslash before a newline is removed before the line is split,
as the shell removes it, so `antler pr merge 1 \` followed by `--yes` on the
next line lists one write whose `argv` ends in `--yes`, where it listed the
write without it (and the hook, which read `--yes` as a command of its own,
gave no decision). This is a deliberate break from the Python's reading.

**`--list-writes` value change, no shape change: four more spellings are
read** (I3). A write run through process substitution (`cat <(antler …)`), a
substitution that opens inside a word (`echo --msg=$(antler …)`, ``x`antler
…` ``, `${x:-$(antler …)}`), a quoted heredoc whose line runs a shell (`bash
<<'EOF'`, `cat <<'EOF' | sh`), or `sh -c -- '…'` is listed where the line
listed none, and the hook asks about it where it gave no decision. A quoted
heredoc fed to anything but a shell is still prose.

**`--list-writes` value change, no shape change: a command from an expansion
is unreadable** (M9). An antler whose command an expansion stands in for --
`antler $ARGS`, `antler $(cat args)`, `antler issue $KEY`, where the shell may
split it into `transition K Done --yes` -- is `"unreadable": true` where it
was clean, and the hook asks about it, as it asks about `xargs antler`. An
expansion after a command with no write under it (`antler pr diff $ID`) is
left alone.

- **The front takes an answer only from a guard.** It tries
  `$ANTLER_WRITE_GUARD_BIN`, PATH, then the plugin's `bin/antler`, and counts an
  answer only when it opens with the line `antler __guard 1` (asked for with
  `--front`, and taken off): an antler older than the guard, or a stand-in that
  exits 0 and prints nothing, is passed over. When none answers, a call that
  mentions antler is blocked (exit 2) and `--list-writes` exits 1, as before;
  the block names both ways to lift it, `./dev/build-go.sh` and, for the
  plugin's own copy, `claude plugin update antler`.

## 2.33.0

### An inline comment on a large pull request finds its file, and a cut diff says so

**`--json` value change, no shape change: `pr diff --json`'s `truncated` is
`true` in two more cases.** On Bitbucket, when the server flags the cut on one
file's entry rather than on the whole response; on GitHub, when the pull
request's file list has a next page (`pr diff` reads the first page). It was
`false` in both, over a list that was not whole.

**On GitHub that first page is now a hundred files, where it was GitHub's
default of thirty** (`per_page=100`, still one request): `pr diff --json`
lists up to a hundred files before `truncated` is set, `pr diff --json-raw` is
that page, and an anchor or a `--file` on files 31 to 100 is found rather than
refused. `--json-raw` is otherwise unchanged.

- **`pr comment --file` on Bitbucket asks for the one file whenever the
  whole-PR diff lacks it**, not only when the response says it was truncated.
  A Data Center server left files out of a 601-file pull request's diff with
  no flag, and an anchor on a file in it was refused. A ranged anchor on a
  file found that way is now checked against that file's own diff; it was
  refused even past a flagged cut.
- **A refusal over a cut list calls it partial.** `pr comment --file` and
  `pr diff --file` both say the file `is not in the part of PR #<id>'s diff
  the server sent` and list `a partial list of the files it did send`, rather
  than `Files that are:`. Neither names Bitbucket any more, since GitHub and
  GitLab cut at a page.
- **`pr diff` says on stderr when the diff came back cut**, in every output
  mode: `antler: PR #<id>'s diff came back cut short, so it does not show
  every change; read one file with:  antler pr diff <id> --file <path>`.
  Stdout is unchanged.
- **`pr diff --file` on Bitbucket** reads a file a per-entry cut left out from
  the per-file diff, as it did past a flagged response.

### A Jira field's id is carried beside its name, and `issue --json-raw` says what it carries

**`--json` shape change, additive: `extraIds` and `valueIds`.** A custom
field whose value is an object with an id beside its name -- an Advanced
Roadmaps Team, `{"id": 1460, "name": "…"}`, which is written by its id, and
the name alone left nothing to write it back with -- now has that id beside
it: `extraIds`, keyed like `extra`, on each issue of `issue --field … --json`
and `issue query --field … --json` (`{"customfield_10500": ["1460"]}`, one id
per object of a list), and `valueIds` on each entry of `issue --all-fields
--json`. Each is absent where no value has an id. A version or a component
picker has one too, but is written by its name.

**`extra` and `value` are unchanged from 2.32.0.** Earlier in this release
(c10906eb) such a value read `<name> (id <id>)` inside `extra`, `value` and
the formatted output; that is reverted, because a version or a component read
back that way and written with `--field` was refused. They read `<name>`
again, and the formatted output shows no id. An option (`{"value": …, "id":
…}`) has no id beside it. `--json-raw` is unchanged.

- **`issue --help` says which fields a raw read carries.** Its `--json-raw`
  line adds that a single issue is the fields the command asks for plus each
  `--field`, so a custom field not named is absent, not unset, and names
  `--field <name or id>` and `--all-fields --json-raw` as the ways to read
  one. The `antler_issue` MCP tool's `json_raw` says the same, and every
  tool's `json_raw` now promises the fields "the server sent that the model
  leaves out" rather than every field the model leaves out.

### `github.project` names the owner everywhere, and the TUI is walked against GitHub, GitLab and Jira Cloud

No `--json` or `--json-raw` change: what changes is which requests are made,
so commands that failed now answer.

- **A GitHub repository spelled `owner/repo` is no longer joined to
  `github.project` again.** With `github.project` set to the owner -- the
  command `antler tui` hands a person for "Repos in the project" -- `antler
  status`, `antler log`, `antler pr list`'s labels and seen keys, and the
  TUI's Needs you and My PRs asked for `owner/owner/repo` and failed. A repo
  carrying a slash is taken whole on every host; a bare Bitbucket slug is
  joined to its project as before.
- **`antler issues` and the TUI's issue tab no longer read a GitHub owner as
  a repository.** A `github.project` with no slash is no project for GitHub's
  issues, which then come from every configured repository, as with none set;
  one naming `owner/repo` is read as before.
- **In `antler tui`, a wiki that cannot be searched offers no Search row**
  (a GitLab wiki's only answer was a refusal), its root row reads `GitLab wiki
  - spaces` rather than `- search`, and a menu key whose role the
  organisation does not fill says so in the help's words -- `the code host:`,
  `the wiki:` -- rather than `bitbucket:` or `confluence:`.

### `antler tui` keeps what it had, copies anywhere, and shows a pull request whole

No `--json` or `--json-raw` change. `pkg/wiki` gains `Words` and the optional
`Vocabulary` interface, which both shipped wiki adapters satisfy (Confluence
names itself "Confluence", a GitLab project's wiki "GitLab wiki"). `antler tui`
gains `--mouse`, and **`tui.mouse` now defaults to off**: it was on unless set
to `false`; a `false` written then still means off, and `true` turns it on.

- **A failed refresh keeps the last good rows.** `r`, `R`, the refetch timer
  or a write's refetch failing -- a VPN blip -- no longer puts the error where
  the rows were. The rows stay, and say so: `12 rows, 7m ago; refresh failed
  2m ago — ! for why` on the status line, `(12!)` on a tab, `· refresh failed
  2m ago` on a detail pane, and on each Overview widget; `!` opens the
  failure. The Overview's header says `refreshed` with the age of the last
  read that succeeded -- it said "refreshed just now" over widgets that all
  failed -- and `read failed` when none did. A first read that fails still
  shows the error. An issue's comments are kept too: a failed read of them
  was shown as `(no comments)`, and on a refresh replaced the comments that
  were there; it now keeps them, marked, and a first one that fails reads
  `Comments could not be read` with the reason.
- **Copy works on every platform.** `y`, `Y` and `i` use pbcopy on a Mac and
  otherwise the first of wl-copy, xclip and xsel that takes the text; with
  none, or over SSH, they hand it to the terminal as OSC 52, which reaches the
  clipboard of the machine you sit at. The status line says which (`copied:
  … (via wl-copy)`). With nothing marked and no command on the status line,
  `y` copies the antler command that reads the row -- `antler pr 823 --repo
  PROJ/repo-one`, `antler issue PROJ-100` -- as the help always said; it used
  to copy the status line, `2 rows, just now` included.
- **The mouse is the terminal's unless you ask.** Capture is off by default,
  so a plain drag selects text again; `tui.mouse: true` or `antler tui
  --mouse` turns it on, and the wheel then scrolls the pane under the pointer.
- **Prompts show what you type.** `/`, the JQL row and the other prompts
  scroll to keep the cursor in view, with `…` where text is hidden, and edit
  in place: `←`/`→`, `Home`/`End` or `Ctrl+A`/`Ctrl+E`, `Delete`, `Ctrl+W`
  (the word before the cursor) and `Ctrl+U` (the line).
- **A pull request's own overview says whether it passed and can merge.**
  `Checks 1 passed, 1 failed` and `Merge conflicted` (or `can merge`,
  `cannot merge`, `not decided yet`), with each check and what blocks a merge
  listed under them -- the reads `antler pr checks` and `antler pr`'s merge
  check make, asked when the pull request is opened, never for a list row. A
  read that fails is one line of the overview. Its description is drawn as
  Markdown, as an issue's from GitHub or GitLab is.
- **`t` is listed for what it does.** It hands over `antler issue transition
  <KEY>`, which lists the moves and writes nothing, so `?` lists it with the
  reads, its hint reads `list them with:`, and `--read-only` does not refuse
  it.
- **A role that cannot be opened no longer stops the TUI.** A filled role
  whose source cannot be opened -- code on Bitbucket Cloud, a missing
  credential -- keeps its menu row, and its menu says why in `antler`'s own
  words for that source; everything else opens. A section reading it is
  left off the board with that reason under `?`.
- **The host's words, everywhere.** A decline's confirmation and outcome read
  `Close pull request #823` / `close done` on GitHub and GitLab, as the key
  already did, and `3` and its menu are named by the wiki's source
  (`GitLab wiki`), not "Confluence".

### `antler tui` keys a newcomer can find, and an editor that opens

No `--json` or `--json-raw` change. `pkg/forge` gains `Words`, the optional
`Vocabulary` interface every shipped code adapter now satisfies, and the
capability `FeatureDraftEdit` (Bitbucket and GitLab declare it, GitHub does
not).

- **The status row teaches the keys.** It ends in `? help` on every screen,
  shows a key whole or not at all (never `j/`, `Esc b` or `0 men` at 80
  columns), names the screen's main write (`v approve`, `c reply`, `C new PR`,
  `a assign me`), and when it is short gives way in a fixed order: the
  breadcrumb down to its last screen, then the keys least worth knowing, then
  `! error`, then the rest of the breadcrumb, then the status, cut with `…`.
  A confirmation or a prompt shows its own keys there (`y send · Esc cancel ·
  r request`, `Enter ok  Esc cancel`), never the list's.
- **`?` is one thing.** It opens the help as a screen of its own on every
  screen -- it filled the detail pane on most, and Esc then went back a
  screen -- and `?` or `Esc` closes it, back on the row you left. The help
  says that `h`/`l` switch sections and `←`/`→` go back and in.
- **The typed `yes` talks back.** Its prompt reads `type yes and press Enter
  to send · Esc cancels`; a wrong word clears and says `type yes to send —
  Esc cancels` instead of doing nothing. `Ctrl+C` in a confirmation or a
  prompt does what `Esc` does there, where it was swallowed; it never sends,
  and a write already on the wire still reports how it went.
- **Tabs and keys in the host's words.** A tab row too wide for the terminal
  shows whole tabs with `‹` and `›` where some are hidden, scrolling to keep
  the active one; a tab not fetched yet reads `…`, not `--`. A key the code
  host cannot carry out -- `u` and `W` on GitHub, `X` on GitLab -- is refused
  as it is pressed, naming the host, rather than after its confirmation
  opened. `x` is `close` on GitHub and GitLab and `decline` on Bitbucket, and
  the code menu is titled with the host's own name. "Repos in the project"
  with no project configured says which `antler config set` names one,
  rather than asking the host and showing its "pass --project <owner>".
- **Detail panes read like the Overview.** A pull request's and an issue's
  detail are labelled facts in one column under the title, then `Reviewers
  (2)`, `Description`, `Comments (3)` headings; times within the last week are
  ages (`3h ago`), older ones the local date and minute.
- **`$EDITOR` like git.** `$VISUAL` comes before `$EDITOR`, then `vi`, and
  the value is run through `sh -c` as git runs it, so `code --wait`,
  `subl -w` and `emacsclient -t` open (on Windows it is split on spaces). An
  editor that cannot be started says `could not start the editor "…"`; it used
  to read as "nothing written -- cancelled".

### `antler tui` writes keep what you typed

No `--json` or `--json-raw` change.

- **A write that does not go out no longer loses its text.** A comment,
  reply, inline comment or edit whose preview was refused or whose send
  failed (a 409, a timeout) ended in a modal whose "any key to close" threw
  the text away. The failed modal now offers `e: reopen in editor`, which
  keeps the text as a draft and opens the editor on it with the reason under
  the scissors line (a create the planner refused reopens the same way), and
  closing it -- or cancelling a confirmation with `Esc` -- keeps the text as
  a draft in `~/.local/state/antler/drafts/` (mode 0600; the status line
  says where). The next time the same write is opened on the same target,
  the editor opens on the draft; a write that goes out deletes it, and
  emptying it in the editor discards it. A draft holds only what was typed
  above the scissors line, never the quoted context. One whose write may
  have gone out anyway -- still sending when you quit, or a send the server
  may have taken before it stopped answering -- says "this write may have
  gone out; check before sending" when it is offered. An edit's draft is
  offered only while the pull request's title and description are still the
  ones it was edited from: after someone else changed them, the editor opens
  on the current text and the status line says where the older draft is, so
  an old draft cannot silently put a newer description back.
- **A write's outcome is never dropped.** `Esc` while a write was sending
  closed the modal, and the outcome that landed afterwards went nowhere: a
  failure vanished, and a success left the screen showing the old state. It
  now reaches the status line (`approve #823 sent`, or `… failed: <reason> —
  press ! to see it`) and stays until the next key; a success still forgets
  what it changed and refreshes the screen, and a failure keeps its text as
  a draft.
- **Errors can be read.** A write's failure was one line cut at the edge with
  no ellipsis, and a panel's ("could not be read: ANTLER_HTTP_") no better.
  The modal now wraps an error over as many lines as it takes and scrolls
  when it is taller than the screen can spare; a list's or an Overview
  panel's error wraps into the rows it has free; and every cut says so with
  `…`. `!` opens the error on show, or the last one raised, in full, and the
  status row's keys lead with `! error` while there is one. `y` copies the whole
  error when an error is what is shown, where it copied "read failed".
- **The confirmation says what will happen, in words.** It was the gate's
  dry-run transcript, a comment's line breaks escaped inside cut-off JSON,
  with "[dry-run] nothing was sent." right above "y to confirm". It now leads
  with the action, the repository and host, what the planner or gate said,
  and the text that will be sent as written -- wrapped, scrolling when long;
  a write with no text says what it changes. `r` shows the exact request
  under it, still the gate's own bytes, and the closing line reads
  "Preview — nothing sent yet." The command line's `--dry-run` output is
  unchanged.
- **A Bitbucket verdict sent under a guessed user slug says so.** When the
  slug is not found, approve, needs-work and unapprove are addressed by the
  login, and `antler` says so on stderr; the TUI said nothing, so the verdict
  looked like any other. The confirmation, the result, a failure and a late
  outcome now carry the same `warning: no user slug for ...` line.
- **Closing a write's result reads the screen again.** The refresh a
  successful write asked for landed while its modal was open and was
  dropped, so the list it changed read "loading..." until something else
  reloaded it. Closing any other modal does the same for a list a late
  success refreshed behind it.

## 2.32.0

### `antler setup detect`

A new `--json` shape, additive: a new command.

- **`antler setup detect <product> [address]`** asks a server, without
  signing in, which deployment of a product answers at an address: `jira`,
  `confluence`, `github`, `gitlab` or `bitbucket`, the address a host, a URL or
  a link into the server (`github.com` and `gitlab.com` when left out for
  those two). It sends unauthenticated GETs and nothing else, follows no
  redirect, and exits 0 when the answers decide (`found`) or ask the person
  (`ask`), 3 when the host does not answer at all (`unreachable`, the code
  every command gives an unreachable host), and 1 otherwise, after printing.
  It is a read, but not an MCP tool, and the write guard never approves it
  outright: either would let an agent probe any host it names without a
  prompt. For the same reason `setup add` and `setup edit` ask no server
  under `--dry-run` without a terminal (the guard approves a dry run, and the
  write queue previews with one): the summary says the deployment is
  detected when the change is written, and `--deployment cloud|dc` decides
  it now.
- **`--json`** is one document: `product`, `host`, `outcome` (`found`, `ask`,
  `absent`, `not-api`, `unreachable` or `unsupported`), `deployment` (`cloud`,
  `dc` or `saas`; `""` unless found), `contract` (the contract id, `""`
  unless found), `why` (the evidence, in a sentence), `confluenceOnSite` (Jira
  found on Atlassian Cloud with Confluence on the same site), and `probes`,
  one object per request sent: `path`, `status`, `contentType`, `body`
  (`json`, `html`, `empty` or `other`), `redirect` (`""`, `same-host` or
  `other-host` -- never where it pointed), `keys` (a JSON body's top-level
  keys in the server's order, never a value; `[]`, not null) and `error`
  (present only when the request got no answer).

### `antler setup add`, `edit`, `remove` and `default`

No `--json` or `--json-raw` change.

- **Four commands write a workspace**, each a profile under
  `~/.config/antler/profiles/` and, where it says so, `defaultOrganisation`
  in `config.json` -- never a credential, never `defaultProject`. `setup add
  <name>` creates one from `--jira`, `--confluence`, `--github`, `--gitlab`
  and `--bitbucket`, with `--project`, `--repo`, `--deployment cloud|dc` and
  `--default`; `setup edit <name>` changes one it can read back without loss
  (`--drop`, `--no-project` beside those); `setup remove <name>` deletes one,
  refusing the default without `--default <other>` or `--no-default`; `setup
  default <name>` sets `defaultOrganisation`. Each prints every file and key,
  then asks at a terminal, refuses without one unless `--yes`, and writes
  nothing under `--dry-run`, which also prints the steps the write would end
  with, each as `[dry-run] after the write: ...`.
- **`antler __write-commands`** lists the four with scope `config`, and
  **`antler __write-tools`** offers them as `setup_add`, `setup_edit`,
  `setup_remove` and `setup_default` (46 tools, from 42). Neither document's
  shape changed.

### `antler setup`, the wizard

No `--json` or `--json-raw` change.

- **Bare `antler setup` asks, a question at a time**, where it printed the
  group's help: with nothing installed, what you use, each address, the
  token (echo off, signed in with before anything is stored), the Jira
  project, the repositories and a name, then one preview of every file, key
  and token and one yes; with a workspace installed, a menu to add, start
  from an example in `examples/profiles/`, import, edit, delete, make
  default and test. It writes through the same engine as `setup add`,
  `edit`, `remove` and `default`, and nothing before the preview's yes.
- **Without a terminal it refuses** (exit 1) before any question, naming
  `antler setup detect`, `setup add`, `setup edit`, `setup remove`, `setup
  default` and `antler auth add`. It is not an MCP tool, and not in
  `__write-commands`: like `antler tui`, it is a read that asks before each
  write.
- **`antler auth add` and `auth setup` on a GitHub source** name
  `https://github.com/settings/tokens` as where to issue the token, not the
  API host.
- **An example's placeholder site is never an answer.** `antler setup`'s
  address question, when it starts from an example, shows the example's host
  as a hint (`e.g. your-site.atlassian.net`) and asks again at Enter, so
  nothing is probed and no token is sent to a name that may be somebody's real
  site. `your-site.atlassian.net` itself is refused as an address by `setup
  detect`, `setup add`, `setup edit` and the wizard: type your own site's.
- **The menu's "Import a profile file" names the file it will write**
  (`write   ~/.config/antler/profiles/<name>.json  (new profile ...)`)
  before asking, beside what the file declares.
- **"Start from an example" with `gitlab-com.json` asks no address**:
  gitlab.com is a product choice there too, as GitHub's github.com is.
- **The menu's Edit keeps an address on Enter**, showing it as the answer
  Enter gives, unless it is still an example's placeholder; three Enters at a
  placeholder say the address is unchanged, not that the product was left out.
- **The release archives carry `examples/profiles/`** beside the binary, where
  the menu's "Start from an example" looks, so it works from a download and not
  only from a checkout.

### No credential for an example's placeholder host

An additive `--json` change: `context --list --json`'s `sources[]` gain
`placeholder`. Otherwise error and prompt text only.

- **No token is asked for, stored for, or sent to an example's placeholder
  host**: `your-site.atlassian.net`, `example.com`, or any name under
  `example.com` -- the hosts `examples/profiles/` ship, each a real server
  somebody runs. `antler auth add` refuses one before any prompt, `antler auth
  setup` skips it and carries on, and the setup wizard asks no token for one,
  each saying `<source> still points at the example's placeholder <host>; set
  your own address first: antler setup edit <workspace> --<product> <your
  site>`. Every read refuses to build a client for one in the same words,
  before the vault is read -- where it used to say `store one with: antler
  auth add ...` -- so a token an older antler bound there is not sent either.
- **`setup add` and `setup edit` name that edit as the next step** for each
  source on a placeholder, in place of `antler auth add`.
- **`antler auth add` and `auth setup` name an Atlassian Cloud site before the
  token is typed**: `for <host>; issue a token at
  https://id.atlassian.com/...`. The site used to appear only once the token
  was stored.
- **`antler context --list --json`'s `sources[]` gain `placeholder`**
  (`true` for a host on an example's placeholder, else `false`), and
  `doctor.sh` skips such a host's probe, saying which `setup edit` sets the
  address, rather than probing a stranger's server.

### A workspace with no repository is not a dead end

No `--json` or `--json-raw` change; error and prompt text, and one Go type.

- **`antler mine` and `antler issues` on GitHub or GitLab with no
  repository** keep their first line (`no repository was named and source
  ... has none configured`, `a GitLab issue search names one project, and
  source ... has none configured`) and add `add one with:  antler setup edit
  <workspace> --repo owner/name` (`group/project` on GitLab), or, for an
  organisation `setup` cannot edit, the `antler config set <kind>.repos ...`
  that `antler tui` names. GitHub's `mine` no longer asks the server who you
  are first: the refusal comes before any request.
- **`antler pr list`** and every other command reading the code host's
  repositories say `no repos configured, and --repo was not passed.` and the
  same `add one with:` line, where they said `Add some to <config.json> or
  pass --repo`.
- **`setup add --github`/`--gitlab` with no `--repo`, and the wizard's
  preview,** say `no repository, so antler mine and antler pr list have
  nothing to read; add one with antler setup edit <name> --repo owner/name`;
  the wizard's repository question says what Enter costs. **The wizard's
  closing line** is chosen from what it wrote (`antler mine`, `antler pr
  list`, `antler spaces`, or that `setup edit`), with `--for <name>` and
  `antler setup default <name>` for a workspace that is not the default, and
  **`setup add`'s** next steps say the same for one.
- **Go: `pkg/tracker.NoDefaultProjectError`** is the type GitHub's and
  GitLab's `DefaultProject` (and `Search` naming no project) return when the
  source configures none, so a caller can add its own step. Its text is
  unchanged.

### `antler auth test` on Atlassian Cloud

No `--json` or `--json-raw` change.

- **`antler auth test` asks a Cloud source the Cloud question.** It built its
  request from the credential's row alone, which carries neither a source's
  contract base path nor its deployment, so a Confluence Cloud source was
  asked `/rest/api/user/current` (a 404 on Cloud; the wiki lives under
  `/wiki`) and reported FAIL for a working token. It now builds the target from
  the source's contract, as `whoami` and the setup menu's "Test sign-in" do.

### `antler tui` starts for an organisation that fills one role

No `--json` or `--json-raw` change.

- **An organisation filling only some of the roles starts.** A Jira-only one
  was refused (`organisation "x" fills no "code" role, so there is nothing to
  ask.`) and so was one whose code host names no repository (`no repos
  configured. ... or pass --repo`, which `antler tui --repo` repeated, since
  `--repo` qualifies `--pr` alone). Now a role the organisation does not fill
  has no menu row, no derived tab and no Overview widget, and a section
  written for one is refused by its title, as a wiki section always was. A
  code host naming no repository gets a `No repository configured` row at the
  top of the code menu, whose pane shows the exact `antler config set ...`
  command that adds one (`Enter` puts it on the status line for `y`);
  `My PRs` says the same, `Needs you` is not drawn, and a notifications
  section is refused by its title, since each reads every configured
  repository. An organisation filling none of `issues`, `code`, `wiki` or
  `ci` is still refused, naming its profile. A role that is filled and
  cannot be opened still stops the program.

### Example profiles to start from

No `--json` or `--json-raw` change.

- **`examples/profiles/`** holds `github.json`, `gitlab-com.json`,
  `atlassian-cloud.json` and `jira-confluence-dc.json` (organisations
  `github`, `gitlab`, `atlassian` and `datacenter`), each at the current
  schema with placeholders a person replaces and a `description` naming each.
  `antler profile import examples/profiles/github.json` installs one as
  shipped; edit the installed copy afterwards.

### No profile, no dead end

- **`antler status --json` with nothing resolved exits 1 and prints no
  document.** It printed `[]` and exited 0 on a machine with no profile, or
  with several and none selected -- the same answer as an organisation with
  nothing to report. It now fails as `whoami` does, with the same message.
  An organisation that fills neither `issues` nor `code` still prints `[]`.
- **With no profile installed, every command that needs one names the way
  out** (stderr, exit 1): `antler setup`, `antler profile import <file>` (or
  `examples/profiles/github.json`, named by its absolute path beside the
  running binary, and left out when there is none), and `antler context
  --list`. Its first line is
  unchanged: `no profiles found on the search path, so there is nothing to act
  on`. `auth test`, `auth setup` and `auth add` keep their own first line and
  add the same steps; `auth list` and `profile list` print them after their
  empty listing (exit 0, text only). `board list`, `issue fields` and
  `issue create` report the missing profile rather than a missing project.
- **`antler context --list`** (text) ends with `searched for profiles in` and
  one line per directory on the search path; with nothing found, the next
  steps above.

### `context --list --json` sources carry `deployment` and `public`; `doctor.sh --dev`

An additive `--json` change.

- **`antler context --list --json`'s `sources[]` gain `deployment`** (`dc`,
  `cloud` or `saas`, the resolved contract's; `""` when no contract serves
  the source) **and `public`** (the source's own declaration, `false` when
  absent). `doctor.sh` picks the endpoint it probes by them: `/status` on
  Atlassian Data Center and Cloud, `/meta` on GitHub, `/api/v4/version` on
  GitLab (a 401 counts as the host answering), `/login` on Jenkins -- never
  with a credential. It probed `/status` on every host.
- **`./doctor.sh` is the user's check; `./doctor.sh --dev` adds the
  developer's**: the people roster, leftovers from `atl` (the two that leave
  writes ungated still fail in every mode), links into a linked worktree or
  another checkout, the checkout's `profiles/` and committed completions, and
  contract versions (a source no contract serves still warns in every mode).
  Its host section no longer says it needs the corporate VPN, and its hint
  for a host that does not answer follows antler's own errors.

### The network hint fits the host

No `--json` or `--json-raw` change; error text only.

- **An unreachable host, or HTML where the API should be, no longer asks
  about a VPN on Atlassian Cloud, github.com or a public GitLab.** Those
  messages end `Check your network connection, or the host's status page.`
  A Data Center deployment, Jenkins, and a GitLab whose source is not
  `"public": true` keep `Is the VPN up?`. The exit codes are unchanged (3 for
  an unreachable host). `antler setup detect`'s phrase follows the same rule
  from the address alone.

### The root help says what antler is; server flags only where they apply

No `--json` or `--json-raw` shape change. A refusal and an MCP schema
change, below.

- **`--json-raw` is refused (exit 2, naming the flag) by `context`,
  `config`, `auth`, `profile`, `pack`, `setup`, `skill`, `completion` and
  `mcp`**, each with every verb under it. They read no server's document and
  print no body; `--json-raw` was taken as `--json` there. **`--max-chars` is
  accepted by them and changes nothing**, as before, so `alias
  antler='antler --max-chars 0'` keeps working on every command. Their help
  no longer lists either. `--json` is unchanged.
- **The MCP tools for those commands take no `json_raw` or `max_chars`**:
  `antler_context`, `antler_config`, `antler_config_get`, `antler_auth_list`,
  `antler_auth_test`, `antler_profile_list`, `antler_profile_show` and
  `antler_pack_list`. A call passing either is refused by name (`no such
  argument`). Every other tool keeps all four root parameters.
- **One-line descriptions name a product only where the command is that
  product's alone**, which also changes the MCP tool and write-tool
  descriptions built from them: `issue` is "fetch an issue", `pr` "fetch a
  pull request", `page` "fetch a wiki page by id or title", the `issue`
  writes "an issue", `issue watch`/`unwatch` "(not GitHub)", `whoami`
  "check every credential and show the active configuration".
- **`antler --help`** opens with a fixed tagline and, when something
  resolved, `Acting for: <organisation> -- see antler context`, in place of
  the active profile's description, and lists the commands under eight
  headings. `--version`'s help is "print the version", and every `--limit`
  says what it limits.

## 2.31.0

### `pr merge --method`, and a Bitbucket review addressed by slug

No `--json` or `--json-raw` change.

- **`antler pr merge <id> --method merge|squash|rebase`** says how a pull
  request lands. On GitHub it is sent as `merge_method`; with no flag the
  repository's own `allow_merge_commit`, `allow_squash_merge` and
  `allow_rebase_merge` are read first and the first allowed of merge, squash,
  rebase is used, and the confirmation says which. Before, no method was sent
  and a squash-only or rebase-only repository answered 405 with no way to
  choose; the TUI's merge gets the same default. A method the repository has
  switched off is refused by name, with the ones it allows, before anything is
  sent. On GitLab `--method squash` sets the merge call's `squash`, `merge`
  sends `squash: false`, and `rebase` is refused by name (GitLab's rebase is a
  separate action that does not merge); with no flag nothing about squash is
  sent and the project's own setting decides, and a project set to always
  squash may squash a `--method merge` too (unmeasured). Bitbucket Data Center
  refuses `--method` by name: its merge strategy is a repository setting the
  pull request does not carry. The `pr_merge` tool
  gains a `method` parameter with it.
- **`pr approve`, `pr needs-work` and `pr unapprove` on Bitbucket address the
  participant by the user's slug** rather than the login, which differs for an
  e-mail-style or mixed-case username (`j.doe@corp.example` is
  `j.doe_corp.example`). It was the login, so such an account's verdict went
  to a participant that does not exist. The slug is the one the pull request
  lists beside the login (its author, reviewers or participants, one read of
  the pull request); failing that, the user directory's, filtered by the login
  and read up to 50 pages of 100. Where neither names it -- an account the
  directory hides, or a directory that answers this PAT 401, 403 or 404 -- the
  review is addressed by the login, as it always was, and stderr says so in
  one line (`antler: warning: no user slug for "<login>" on the pull request,
  and ...`); `--dry-run` shows the path chosen. Nothing that used to be sent
  is refused. Checked against the vendored specification and recorded
  fixtures only.

### `pr create` on GitLab refuses a reviewer it cannot resolve

No `--json` or `--json-raw` change.

- **A `--reviewer` (or tagged reviewer) GitLab does not know, or whose lookup
  fails, refuses the create by name before anything is sent**, `GitLab does
  not know a user "<login>"` and `nothing was sent: ...`, exit 1, under
  `--dry-run` too. It used to be dropped and the merge request opened without
  it, so the review was never requested; the printed reviewers were the only
  sign. `pr edit` already refused so.

### Every `--json` time is ISO 8601; a Jira Cloud user's `id` is its accountId

**`--json` shape changes**, in `log --json`, `status --json` and every Jira
document that carries a user, as follows.

- **One time format: every time in `--json` is ISO 8601.** `log --json` and
  `status --json` wrote some times as epoch-millisecond numbers, where every
  other document writes a timestamp. They are now UTC strings with a
  three-digit fraction, `2026-09-09T10:35:05.000Z`; the number the quiet clock
  and the seen marks compute with is unchanged, only how it is written. A
  reader parses `Date.parse(x)` / `time.Parse(time.RFC3339Nano, x)` where it
  read a number. The fields that changed:
  - `antler log --json`, in every row of `changed`, `waiting` and `watching`:
    `updated` (number to string, `null` when the server gave no stamp); in a
    `waiting` row also `activity` (still omitted when no activity answered) and
    `pinged` (the last chase: a string, `null` where it was `0` for none).
    `quiet_ms` is a duration and stays a number of milliseconds.
  - `antler status --json`, in every row: `updated` (string, `null` where it
    was `0` for no stamp). In a `--waiting` row's `waiting` object, `sinceMs`
    is renamed `since` and `pingedMs` is renamed `pinged`, both strings
    (`pinged` still absent when there was no ping); `quietMs` and
    `staleAfterMs` are durations and keep their names and numbers.
  - The review poller in `mod/` reads `waiting.since`.
  - `--json-raw` is unchanged: it is the server's own time.
- Every Jira `--json` document that carries a user (`issue`, `issues`, `mine`,
  `issue query`, `board show`: `assignee`, `reporter`, `creator`; `issue
  comments`, `issue history` and `issue attachments`: `author`): on Jira
  Cloud a user's `id` is now the account's `accountId`, where it was `""`
  because Cloud sends no `name`. Data Center is unchanged (`id` is the login;
  `key` stands in for an account with no login). `id` is the same value
  `whoami` reports, so an id read from one document matches the other.

### `pr comments` reads every page, and says when `-n` cut it

**`--json` shape change: `pr comments --json` is an object, no longer an
array.** It was `[<thread>, …]`; it is now `{"threads": [<thread>, …],
"truncated": <bool>}`. Each thread is unchanged. A consumer reading `.[]` reads
`.threads[]` instead, and `jq '.threads | length'` is the count. The object is
there because the array had no room for `truncated`, and without it a busy pull
request's `--unresolved` answered `[]` exactly when its open threads were the
ones not read. `--json-raw` is unchanged: the one page of comment activities it
always was.

- **Every page is read, up to `-n`** (default 100): Bitbucket's activities
  follow `nextPageStart` until `isLastPage`, GitLab's discussions `X-Next-Page`,
  and GitHub's two comment listings `Link: rel="next"`, each listing up to
  `-n` of its own. It was one page on every host, cut with nothing said:
  Bitbucket lost the oldest threads, GitLab and GitHub the newest. `-n 0` now
  reads every page (up to 50 of them) where it was the server's default page.
- **`truncated` is `true` when `-n` stopped the walk with more on the
  server** -- the name `pr diff --json` and `ci log --json` give theirs. No host
  counts threads, so there is no `total`. A plain-text listing says so on the
  line under its count: `(first 100 read; more exist, so the oldest threads
  are not here -- raise -n to read further)`, `newest` on GitLab and GitHub.
- **The MCP tool `antler_pr_comments` answers with the same object.**
- **`pr comment --reply` and `comment resolve` on GitLab find a note in any
  discussion**, where one past the twentieth was refused as `no comment #N on
  merge request X`. No shape change.

### `antler tui` never draws a cap as a list's total

No `--json` or `--json-raw` change; this is the terminal browser.

- **A tab, a list's title and the status row say when a cap cut the list**:
  `(50 of 312)` and `50 of 312 rows` where the server counted -- an issue
  list, a board, a wiki search -- and `(50+)` where it said only that more
  exist, or came back full and said nothing -- pull requests, repositories,
  branches, wiki spaces. They said `(50)` and `50 rows`.
- **An issue's comments are its newest fifty, oldest first**, under a line
  saying how many older ones were not loaded, and a pull request's Comments
  screen ends with `antler pr comments`' line when the host's walk stopped
  before the end.

### `issue comments` on Jira is the newest `-n`, not the oldest

No `--json` shape change: `issue comments --json` is the array it was, oldest
first. Which comments are in it changes, and `--json-raw`'s order does.

- **The comments are the newest `-n`** (default 20), where they were the
  oldest: Jira was asked with no order, answered oldest first, and a cap kept
  the start of the conversation. It is now asked `orderBy=-created`, and the
  page turned round. A server that ignores `orderBy` -- its page arrives oldest
  first -- is asked again with `startAt` for the last page, so the answer is the
  newest either way.
- **`--json-raw` is the server's page as it came**, which now runs newest first
  (or is that last page, from a server that ignored the order).
- **The text header says what was left out**: `PROJ-1: 20 of 30 comments`
  is followed by `(10 older ones not loaded; raise -n to read them)`.

### A Jenkins log's tail is its end, `--full` says where it stopped; GitHub's reviewer candidates are all of them

No `--json` or `--json-raw` shape change; these change what is in them.

- **`ci log` (and `ci build`'s failing-step tail) on Jenkins is the end of
  the log**: `consoleText` is read to its end, keeping only a window of its
  last lines as it arrives, where it read `consoleText` from the start, kept
  the first 64 MiB and took the last lines of that -- the middle of a log past
  64 MiB. Still one request. A step's log, which Jenkins serves only as
  `logText/progressiveText`, is that one read from 0, kept the same way.
  `progressiveText` is not asked from an offset: Jenkins answers it by holding
  the text from the offset in memory before it replies, so a size probe from 0
  would have made the server hold the whole log.
- **`ci log --full` says when it stopped at 64 MiB**, on Jenkins and on
  GitHub (per job's log): a last line on stdout, `[... the log continues past
  the 64 MiB antler reads of it, so this is not all of it]`, a note on
  stderr, and **`"truncated": true` in `ci log --json`**, which was always
  `false` for `--full`. It used to end at the cap as if the log did. A GitHub
  job log the cap cut also marks a tail `truncated`.
- **An HTML page answering a Jenkins log read is refused**, `<host> answered
  with HTML, not the text asked for. Is the VPN up?`, exit 1, where it was
  printed as the log. In antler tui it stays on screen as a host-wide failure,
  as an HTML answer to a JSON read does.
- **`reviewers` on GitHub lists every collaborator**, paging 100 at a time,
  where it listed the first 30. More than 2000 is refused by name rather than
  listed in part.

### A command under `$ANTLER_HTTP_REPLAY` or `$ANTLER_HTTP_RECORD` says so on stderr

No `--json` or `--json-raw` shape change: stdout is exactly what it was.

- **Every command but `antler tui` and the hidden `__` commands writes one
  line to stderr before it runs** while either variable is set: `antler:
  replaying recorded responses from <dir>; nothing here came from a server`,
  or `antler: recording every server response to <dir>`. A program that
  expected an empty stderr from a replayed run now gets that line.
- **An MCP tool call under either carries the line as a note** beside its
  answer (`antler also said (stderr): ...`), where it had none.
- **`antler tui` leads its status row with `REPLAY: not live` or
  `RECORDING`** instead, its stderr being the screen.

### A dry run of a GitHub decline or reopen reports no state

- **`pr decline --dry-run --json` and `pr reopen --dry-run --json` on a
  GitHub source print no document.** They printed `{"state": "declined"}` or
  `{"state": "open"}` -- the state asked for, not one the pull request was in,
  since nothing was sent -- and the text output said `PR #<n> is now
  DECLINED` under `[dry-run] nothing was sent.`. Both now end at the dry-run
  lines, as every other host and every other write already did. A sent
  decline or reopen is unchanged.

### Attachment downloads land only in antler's own folder

No `--json` or `--json-raw` shape change: `key`, `dir`, `saved` (`id`,
`filename`, `bytes`, `path`) and `skipped` (`id`, `filename`, `why`) are as
they were. One value changes: `skipped[].why` is never `"exists"`, as
follows.

- **`issue attachment-get` and `page attachment-get` lose `--out` (`-o`) and
  `--force`**, on the command line and as MCP tool parameters (`out`,
  `force` on `antler_issue_attachment_get` and `antler_page_attachment_get`).
  Either flag is now refused as unknown, and an MCP call naming either is
  refused as `no such argument`. A download always lands in antler's own
  folder, and the commands still print where each file went.
- **A re-download replaces the earlier copy.** A file already in the folder
  was skipped (`exists`, `--force to replace`) and is now fetched again and
  replaced, so `skipped[].why` is never `"exists"` any more; `"too big"` is
  unchanged. A repeated filename on one issue or page lands on the same
  numbered name (`image-2.png`) every run.
- **The folder is `antler-attachments-<uid>/` in the system temp directory on
  every OS**, as it was. `$XDG_RUNTIME_DIR` is not used on Linux: the XDG
  specification reserves it for small files, and it is usually a memory-backed
  filesystem that a few `--all` downloads could fill.
- **The folder is checked before anything is fetched.** One that is a
  symbolic link, is owned by another uid, or is writable by its group or
  others is refused by name (`<dir> is owned by uid N ...`, `<dir> is writable
  by others ...`), exit 1, with what to do. A missing one is created `0700`.
- **A `.part` that is not a regular file is refused**, not written through:
  `<path>.part is a symbolic link, not a download antler left ...`. A regular
  one left by a killed run is removed first.

### The HTTP client: redirected writes, gateway errors, long transfers, throttling

No `--json` or `--json-raw` shape changes; these change which requests fail
and how their errors read.

- **A redirected write is refused, not reported as done.** A write the
  server answered `301`, `302` or `303` used to be followed -- re-sent as a
  `GET` without its body -- and that answer returned as the write's, so a
  bounced write printed success. It now fails (exit 1) with `redirect not
  followed: <host> answered with HTTP <n> to <url>; ... so nothing was
  written`; a `303` says `It may have landed: check it before sending it
  again` instead. A `307` or `308` to the same host and scheme is still
  followed, with the same method, body and credential; one to another host,
  or from `https` to `http`, is now refused the same way (it used to be
  followed with the credential stripped, and failed as a bad token). A write
  answered with a redirect that names no `Location`, which used to read as
  done, is refused too. A Jira search (`antler jql`, `issues`, `mine`)
  answered `301`/`302`/`303`, which used to come back as an unfiltered page,
  fails the same way. Reads sent as `GET` still follow a same-host redirect,
  and a hop from `https` to `http` now drops the credential as a cross-host
  one does.
- **A write answered `502`, `503` or `504` says it may have landed.** It used
  to fail as a bare `HTTP 503 from <host>: ...`; it now reads `no answer to a
  write: HTTP 503 from <host>: ... It may have landed: check it before sending
  it again`, still exits 1, and is still sent once. A read answered so is
  unchanged.
- **Downloads and CI logs are no longer cut off at 30 seconds.** `issue
  attachment-get`, `page attachment-get` and `ci log` (Jenkins and GitHub)
  run as long as data keeps arriving, and fail with `the transfer stalled:
  <host> sent nothing for 30s` after 30 seconds of silence; they used to fail
  at 30 seconds however steadily the body was arriving. A download that fails
  reading now says `download of <path> stopped: ...` where it said `cannot
  write <path>: ...`. JSON reads and writes keep their 30-second limit, and a
  JSON body still arriving when it runs out now fails as `<host> did not
  finish answering within 30s`.
- **A write the server accepted whose answer then did not finish arriving
  says it landed.** Its status line said 2xx (or, for a CI write, the
  redirect it answers with), and the body then hit the deadline, stalled or
  was cut off: it used to fail as the bare read error, which reads as a write
  that failed. It now reads `no answer to a write: <host> accepted it (HTTP
  <n>); its answer did not finish arriving (<why>). Do not send it again`,
  exit 1.
- **A 403 carrying `Retry-After` is throttling, as a 429 is.** GitHub answers
  its secondary rate limit that way. A read is now asked again after the
  host's delay, up to three times and never past the 30-second ceiling, and
  its error names the delay; a write is still sent once, and now also names
  the delay. `antler tui` re-asks one by itself as it does a 429. A 403 with
  no `Retry-After` is unchanged. `ci` on GitHub words such a refusal as
  `GitHub's secondary rate limit refused this request (HTTP 403) and asked to
  wait <d>`, where it said `nothing was retried`.
- **A credential that names no scheme takes a Cloud source's.** One read from
  the old per-source keychain items, against a source whose contract is a
  Cloud deployment, was sent as `Bearer` -- a 401 that reads like a bad token
  -- because the deployment was never consulted. It is now sent as `basic`
  with the source's account, as a vault credential already was.

## 2.23.0 to 2.30.1

Written under "Unreleased" while the version moved from 2.23.0 to 2.30.1, and
never split by release: 2.30.1 has every entry here, an earlier version in that
range some of them.

### GitHub Actions answers the `ci` role

- A `github` source pinned to the new contract `github-actions-saas-v3` fills
  the `ci` role, with every `antler ci` command, `antler pr`'s `build:` line and
  the TUI's CI views. No schema bump, and no `--json` field is added or removed;
  what changes is what some fields mean when the server is GitHub. Documented
  shape, not yet measured against a live server.
- **`--json` shapes, GitHub meanings.** `number` is the run id (eleven digits),
  not a per-workflow sequence. `job` is always `[owner, repo, workflow]`; a
  four-segment `owner/repo/workflow/branch` is a path a person types, never a
  build's `job`, and the branch is in `branch`. `ci rebuild --json`'s `parameters`
  is `[]` and its `queueUrl` the run's page. `ci run --json`'s `queueUrl` is
  usually `""`: GitHub's dispatch answers 204 with no run.
- **Jenkins-visible changes, all wording.** The refusals and confirmations that
  named Jenkins now say "the CI server" or "the job" ("Rebuild it from the CI
  server's web UI", "asked the CI server to stop ...", "(the server gave no
  cause)", "the job gives no default for it"); the merge-build reason no longer
  names Bitbucket ("the pull request, as antler reads it, carries no merge
  commit, ..."); a rebuild or run whose server named no queue item (a Jenkins
  `201` with no `Location`) now prints "the server named no queue item; antler ci
  builds <path> lists the build once it starts", where it printed nothing; `ci
  builds`'s no-covered-repository refusal reads "no repository here is joined to
  the ci source; pass --repo"; `ci`'s ambiguous short path reads "is under more
  than one of jenkins.folders"; `ci jobs`'s `path` and `ci builds`'s `--pr` and
  `--repo` help lines no longer name Jenkins-only settings; and the "supported:"
  list in every unknown-contract refusal now names `github-actions-saas-v3`.

### A credential is sent only to the host it was stored for

- The vault records, beside each credential, the host `antler auth add` or
  `antler auth setup` stored it for, and a request for any other host is
  refused before anything is sent (#289). A credential stored earlier records
  none: it is sent only to a host the configuration in your own home
  directory gives it -- `$ANTLER_CONFIG`, `$XDG_CONFIG_HOME`,
  `$ANTLER_PROFILE_PATH` and `$HOME` ignored -- and bound there on that use.
  Anything else is refused with a sentence saying to re-run `antler auth
  setup`, which now also asks again for a stored credential that records no
  host and that its source's host would refuse. `antler auth migrate` binds a
  copy only where that configuration vouches for the host.
- If your profiles live under a non-default `$XDG_CONFIG_HOME`, or your `$HOME`
  differs from the home directory the user database names, every credential
  that records no host is refused until you run `antler auth setup` once, and
  the refusal says so.
- `antler auth setup` no longer offers to replace a credential bound to another
  host: it leaves it alone, prints the host it is bound to and the one it was
  asked for, and names `antler auth setup --force` and `antler auth add
  <source>` as the deliberate ways to rebind it.
- `antler auth list` (text) adds `bound to https://<host>` to a bound row.

### Attachments are reads

- `antler issue attachment-get` and `antler page attachment-get` are reads now,
  not local writes: they leave `antler __write-commands` and `__write-tools`
  (so they are no longer queued) and are MCP read tools
  (`antler_issue_attachment_get`, `antler_page_attachment_get`). Their default
  destination moves from `~/.cache/antler/attachments/` to
  `antler-attachments-<uid>/` in the system temp directory; `--json` output
  is unchanged, but its `path` values point there.

### `issue create --parent` on GitLab

- `antler issue create --parent <ref>` on GitLab files the new issue as a
  child work item (a Task, unless `--type` names another type) through one
  GraphQL `workItemCreate`, after one GraphQL read that resolves the parent
  before the confirmation (#263). It used to be refused. Written from GitLab's
  documentation and not yet measured live; `--labels` beside it is refused.

### `--json` shape changes

- `antler context --json`: gains `repo`, the configured code repository this
  checkout's `origin` names, or `""` outside a checkout or when it names none
  (additive). One configured repository is not assumed to be this one.
- `antler __write-tools`: each tool gains `args` (its positionals' names, in
  order) and `short` (a one-letter flag mapped to its parameter name), both
  omitted when empty (additive; version stays 1).
- `antler issue create --parent <ref> --json`/`--json-raw` on GitLab (new):
  the document is the work item the GraphQL mutation returned -- `id` (a
  `gid://gitlab/WorkItem/<id>` global id), `iid` (a string), `title`,
  `webUrl`, `workItemType.name` -- not the REST issue a create without
  `--parent` prints (`iid` a number, `web_url`). A create without `--parent`
  is unchanged (#263).

- `antler auth list --json` (additive): each row gains `boundHost`, the origin
  (`https://<host>`) the stored credential is bound to, or `""` for one that
  records none -- missing, still only in the OS credential store, or stored
  before the binding and not used since. No key is renamed or removed (#289).
- `antler log` (additive), on a GitLab code host: a row whose merge request's
  notes and approvals answered now carries `activity`, the newest stamp on
  them, after the keys it always had -- exactly as a Bitbucket row has, and
  still omitted when nothing answered. `quiet_ms` is now measured from that
  stamp rather than from `updated` alone, as `antler status --waiting`'s
  `sinceMs` and `quietMs` are. No key is renamed or removed (#229).
- `antler pr diff <id>` (additive): on Bitbucket past its diff payload cap, the
  file list is completed from the pull request's changes list. The document
  gains `filesListed: true` at the top level, and each file the capped diff
  carried no hunks for gains `hunksMissing: true` (its `hunks` is `[]`, meaning
  "not sent", not "no change"). Both keys are absent when false, so a whole
  diff, and every GitLab and GitHub diff, is unchanged. `truncated` stays
  `true` beside them. `--file <path>` on a file the cap left out now returns
  that file, read from the per-file diff endpoint, instead of refusing it, and
  `--json-raw` emits that endpoint's response (#205, #206).
- `antler pr checks <id>`: a new read, so a new shape: `{id, commit, checks}`.
  `commit` is the pull request's head sha; `checks` is always an array -- `[]`
  means the server reported nothing on it, and a read that failed is an error,
  never `[]`. Each check is `{key, name, kind?, state, rawState, url?,
  description?, updated?, commit?}`: `state` is one of `success`, `failure`,
  `running`, `pending`, `cancelled`, `skipped`, `unknown`; `rawState` is the
  host's own word; `kind` is GitHub's `status` or `check-run`; `commit` appears
  only on a check reported on another commit than the head (a GitLab
  merged-results pipeline's merge commit). `--json-raw` prints the model.
- `antler pr <id>`: gains `checks`, the same array, read by default (additive).
  It is absent under the new `--no-checks`, and absent when the checks could
  not be read, in which case `checksUnavailable` carries the reason (additive).
- `antler pr`, `antler pr list` and every pull-request model on GitHub and
  GitLab: `source.commit` now carries the head sha, as it already did on
  Bitbucket (additive; GitHub's `source.id` keeps carrying it too).
- `antler ci rebuild` and `antler ci abort`: new write commands, so new shapes.
  `rebuild` is `{job, rebuiltFrom, parameters, queueUrl}`: `job` is the job path
  as an array of segments, `rebuiltFrom` the build number it copied,
  `parameters` an array (empty, never absent, for a build without any) of
  `{name, value, class}` as sent, and `queueUrl` Jenkins' queue item (empty when
  it named none). `abort` is `{job, number, stopRequested}`. `--json-raw` is the
  server's reply body, empty for both, so it prints nothing. A `--dry-run`
  prints no document.
- `antler __write-commands` and `antler __write-tools`: gain `ci rebuild` and
  `ci abort`, scope `shared` (additive; the totals are stated once, under `ci run` below).
- `antler ci run <job> [--param NAME=VALUE]... [--from <n>]`: a new write
  command, so a new shape: `{job, from?, parameters, queueUrl}`. `job` is the
  job path as an array of segments; `from` the build number whose values were
  the base, absent without `--from`; `parameters` an array (empty, never absent,
  for a job that defines none) of `{name, value, class, source, notInBuild?}`,
  one for EVERY parameter sent, defaults included -- `class` is the definition's
  class, `source` is `set`, `default` or `from`, and `notInBuild` is `true` on a
  default taken because build `from` did not have that parameter; `queueUrl` is
  Jenkins' queue item (empty when it named none). `--json-raw` is the server's
  reply body, which is empty, so it prints nothing. A `--dry-run` prints no
  document.
- `antler ci params <job>`: a new read, so a new shape: `{job, parameters}`, each
  parameter `{name, kind, class, default, choices?, description?}`. `kind` is
  `string`, `text`, `boolean`, `choice` or `unsupported`; `default` is a string
  (a boolean's is `"true"`/`"false"`) or `null` -- never absent -- when Jenkins
  named none, and always `null` for `unsupported`; `choices` appears for a
  `choice` only. `--json-raw` prints the model, as the other ci reads do. An MCP read tool,
  `antler_ci_params`.
- `antler __write-commands` and `antler __write-tools`: gain `ci run`, scope
  `shared` (additive; 28 shared writes, 42 write tools). Its tool's `param` is
  an array of `NAME=VALUE` strings.
- `antler config --json`: the `tui` block may carry `hide`, a list of tab titles
  (additive; present when the global `tui` states it, or when the project's
  `tui` in force does). A project config states it from schema 3.7.
- `antler ci build` (`stepLogs[].text`) and `antler ci log` (`text`): ANSI escape
  sequences (colour, OSC links and the like) are removed from the log text in
  `--json`, as they are in the text view. Not a shape change; `--json-raw` is untouched.
- `antler context --list --json`: an organisation's `roles` map gains a `ci` key
  (additive; present only when the organisation fills the role).
- `antler ci jobs`, `antler ci build`, `antler ci log`: new read-only commands, so
  new shapes. `jobs` is an array of `{path, kind, state, buildable, last, url}`
  (`state` is `enabled`, `disabled` or `orphaned`; `last` is a build). `build` is
  `{build, stages, stagesUnavailable, stepLogs, failedTests}`; a build is
  `{job, number, result, running, started, durationMs, cause, commit, branch, pr, url}`,
  where `result` is empty while `running` is true and `started` is omitted for a
  build with no timestamp (never the zero time). A stage is
  `{id, name, status, durationMs, error, failedStepId}` (`error` and `failedStepId`
  omitted when empty); `stepLogs` is an array of
  `{stage, step, text, truncated, note}` (`text`, `truncated` and `note` omitted when
  empty); `failedTests` is `{shown: [{class, name, message}], total}`
  (`message` omitted when empty; `total` counts all failures, `shown` is capped). `log` is
  `{job, number, source, step, stage, text, truncated}`.
- `antler board list`, `antler board show`: new read-only commands, so new shapes.
  `board list --json` is an array of `{id, name, type, projectKey}` (`projectKey`
  omitted when the server gave no location); with `--mine` each row also carries
  `open` (the count of your open issues on that board) and `latest` (RFC 3339, when the
  newest was updated), ranked newest first, boards with nothing open left out.
  `board list --json-raw` is the server's page; `--mine --json-raw` is refused.
  `board show --json` is
  `{board, sprint, sprintsMore, noActiveSprint, quickFilter, columns, unplaced, total, quickFilters}`:
  `board` is `{id, name, type}`; `sprint` is `{id, name, state, start, end}` or `null`
  (kanban, or no active sprint; `start`/`end` omitted when the server sent none);
  `sprintsMore` (other active sprints), `noActiveSprint`, `quickFilter` and
  `quickFilters` (`[{id, name, jql}]`) are omitted when empty; `columns` is
  `[{name, statusIds, issues}]` in the board's order and `unplaced` lists the cards whose
  status no column holds, each card `{key, summary, status, type, assignee, points, updated}`
  (`assignee` is `null` when unassigned; `points` omitted when the Story Points field is
  absent or empty); `total` is the server's count. `board show --json-raw` is refused.
- `antler ci builds`: a new read-only command, so a new shape (`--commit` and `--key` read each project in one request, bounded to `--limit` newest builds per job): an array of builds,
  newest first, each as above (`job` is the build's own job, so a search across
  branches and pull requests says which one each came from). An empty search is
  `[]`.
- `antler pr <id> --json`: `build`, new and additive, present only when the
  organisation has a `ci` role and the repository a `jenkins.repos` entry with a
  pull-request project: `{state, number, result, commit, head, stage, url, reason, last}`
  (all but `state` omitted when empty). `state` is `current` (a finished build
  of the head; `result` is its verdict), `running`, `stale` (no build of the head;
  the top-level `number`, `result` and `commit` stay empty, and the newest build,
  of an older commit, is `last: {number, result, commit, running, url}` --
  `result` is empty while it runs; nothing in a stale line is the PR's result), `gone` (the PR job was removed), `unknown` or
  `unavailable` (`reason` says why; the PR itself still prints). A merged PR
  also carries `mergeBuild`, the same shape, judged against the merge commit;
  it is `unknown` for now, because the merge commit is not exposed.
- `antler issue <KEY> --json`: `affectsVersions`, new and additive, Jira's
  Affects Version (`versions`), omitted when empty. The baseline field list
  asks for `versions` now.
- `antler issue query --json`: with `--field`, each issue carries `extra`, keyed
  by custom field id, as `antler issue --json` already does. Without it nothing
  changes.
- `antler issue transitions <KEY>`: new read, the same output as `issue
  transition <KEY>` with no target, under `--json` and `--json-raw` too.
- `antler pr list --json`: unchanged on stdout; when a repo's listing stopped at
  `-n`, a note now goes to stderr (Bitbucket now reports this too, from
  `isLastPage`).
- `antler auth list`: its own `--json` flag is gone; the root `--json` is
  read instead, so `antler auth list --json` is unchanged and `antler --json
  auth list` now works too. The document is unchanged.
- MCP tools (`antler mcp`, and the queue's `__write-tools` schemas): the
  organisation parameter is renamed `project` -> `for`. A command's own
  `--project` (a Jira or Bitbucket project key) was shadowed by it and is now
  the tool's `project` parameter. A caller still sending `project` for the
  organisation to a tool without that flag is refused by name, and any
  parameter a schema does not list is refused rather than dropped. Read tools
  gain `json_raw` (sends `--json-raw`). A successful call's stderr now follows
  its answer as a second text block.
- `antler __classify`: `effectiveScope` is now `""` for the read form of a
  write command, where it was `scope`: `issue transition <key>` with no target
  (it lists the moves) and `issue link --types` (it lists the link types),
  including through their aliases. `scope` and `path` still name the write.
  The antler-queue mod queued both listings for approval, and the write guard
  asked about them; neither does now.
- `antler __write-tools`: new, hidden; `{version: 1, tools: [{name, description,
  inputSchema, path, scope, body?}]}`, one per write command the queue takes
  (`auth` and the hidden names are left out). `body` is the parameter whose text
  is sent on stdin, when the command has one.
- `antler __write-argv <tool> <json-object>`: new, hidden; `{version: 1, argv,
  stdin}`. `argv` is the command line the tool call means, without the leading
  `antler`; `stdin` is the body's text, sent byte for byte, or `null` when the
  tool has none. A refusal (unknown tool, an argument the tool's schema does not
  list, a wrong type) is a message on stderr, exit 2 and nothing on stdout. It
  sends nothing and reads no stdin.
- `antler __classify -- <argv>`: new, hidden; `version`, `path`, `scope`, `dryRun`,
  `help`, `for`, `parseError`. Says what an argv would do as antler's own flag parser reads it:
  `scope` is `shared`, `config`, `local` or `""` (a read), `path` is the write
  set's path for a write, the command's cobra name chain for a read (canonical
  names, never the alias typed) and `null` when nothing resolved, and `dryRun`, `help`
  and `for` follow pflag (`-m --dry-run` is a message, `--` ends the flags).
  `parseError` is pflag's refusal of the argv (a flag missing its value, as a
  trailing `-m`), `""` when it parsed cleanly; an unknown flag is not one. It
  exits 0 for an unknown command and makes no network call. Additive, still
  `version` 1: `effectiveScope` (how far this argv writes: the strongest of
  `scope` and the scope of any mutating flag in effect, shared over config over
  local over `""`, and `""` for `fields export` and `skill emit` without
  `--output`, which only print), `mutatingFlag` (such a flag is in effect),
  `hasDryRun` and `hasYes` (the resolved command defines the flag),
  `unknownFlag` (the argv names a flag the command does not define, which
  `parseError` does not report), `inputFiles` (the values of the command's
  input-file arguments as typed, `[]` when none; a `pack add` git URL is not
  one) and `short` (the command's one-line description).
- `hooks/antler-write-guard --list-writes`: new mode of the write guard (not an
  antler command). Reads a PreToolUse payload on stdin and prints one document,
  exit 0 always: `{"version":1,"unreadable":<bool>,"writes":[{"argv":[...],
  "path":[...],"scope":"shared|config|local"}]}`, one entry per antler
  invocation in command position whose `__classify` `effectiveScope` is
  non-empty (`argv` starts with the program word, `path` is the write set's
  path). `unreadable` is true where the guard cannot read the line, where
  `__classify` could not answer for an antler segment, and where the guard
  would itself prompt about a line this walk found no write in; a caller treats
  it as holding a write.
- `antler __snapshot --dir <name> -- <file>...` / `--verify <name> -- <sha256>=<copy>...` /
  `--remove <name>`: new and hidden, and in `__write-commands` as a `config`
  write, so the write guard asks when anything but the queue runs it. Copies
  each file byte for byte to `<state>/queue/<name>/<n>/<basename>` (the
  directory `seen.json` is in, not the cache, so clearing the cache leaves a
  pending write its file), `<n>` being the argument's index, and prints
  `{"version":1,"files":[{"from":"<abs>","to":"<abs>","sha256":"<hex>"}]}`, the
  digest being of the bytes copied. `--verify` exits non-zero, naming the copy,
  when a copy is missing, not a regular file inside `<name>`, or no longer has
  that digest; it changes nothing. It exits non-zero
  and copies nothing for a file that is not regular or cannot be read, and for a
  `<name>` that is not one plain path element (`/`, `\`, `..`). `--remove` deletes
  that directory; absent is success. Additive, still `version` 1: each `files[]`
  entry gains `text`, the copy's content, when it is valid UTF-8 with no NUL
  byte and at most 64 KiB; it is absent otherwise (an empty file gives `""`).
- `antler __write-commands`: gains `__snapshot`, scope `config` (see above).
- `antler __classify`: a write with no registration of its own (`__snapshot`)
  reports `effectiveScope` equal to its `scope`.
- `antler context --json`: new; `project`, `organisation`, `rule`, `placed`, `reason`.
  `placed` is true when a marker, a repository file or a root chose the
  resolution; a directory where nothing resolved prints empty strings and
  `false`, exit 0. Any other resolution error (a rule that fired and failed,
  such as a marker naming an organisation no longer installed) prints nothing
  on stdout and exits non-zero, as plain `antler context` does.
- `antler log --json`: a worklist row for a GitLab or GitHub issue now carries
  `"kind"` of `"gitlab"` or `"github"`, the tracker source's own kind, where it
  said `"jira"`. A Jira row is unchanged, and so is a pull-request row (`"pr"`).
- `antler context --list --json`: each `organisations[]` row gains `extends` (the
  parent it declares, "" when none) and `lineage` (every ancestor, nearest first;
  [] when none or when the chain does not resolve); a child organisation's
  `roles` now include the ones it inherits, and a child whose chain does not
  resolve lists only its own roles.
- `antler profile list --json`: `"schema"` is now a string, `"major.minor"`
  (`"3.0"`), where it was an integer; a profile may spell it either way and an
  integer 3 reads as `"3.0"`. Not additive: a consumer comparing it to a number
  must compare to the string.
- `antler status --json`: a section whose read was attempted and failed is now
  listed with `"rows": []` and an `error` string (the server's own text) where
  it used to be left out, and `antler status` exits non-zero (1; 3 for an
  unreachable host) after printing the rest of the report. A failed code read
  is one section titled `pull requests and reviews`, the three code sections
  coming off a single fetch. A role the organisation does not fill is still
  omitted, with exit 0. `error` is absent on every section that answered.
  Additive for a consumer that tolerates the key.
- `antler status --json`: a pull-request row gains `draft`, true for a draft,
  which status now lists (#207). Additive.
- `antler issue --json`: an issue gains `creator` (Jira: who filed it, kept
  apart from the editable `reporter`). Additive; absent where a tracker has no
  such distinction (#215).
- `antler pr --json`: the merge check gains `pending`, true while GitHub has
  not finished deciding (`mergeable: null`). `canMerge` is false beside it and
  is not a refusal. Additive (#250, #272).
- `antler pr --json-raw` on a GitHub source returns GitHub's own pull-request
  payload; it used to refuse (#251, #272).
- `antler spaces --json-raw`: when the listing spans several of Confluence's
  pages, one document holding every page's `results` (with `start` 0 and
  `size` the total) instead of the first page alone (#209, #275).
- `antler context --list --json`: gains `"warnings"`, the profile and catalog
  warnings the text listing prints (a key a profile carries that this antler
  ignores, a name defined twice). Additive.
- `antler context --list --json`: gains `"markers"`, each clone pinned with
  `antler context --init` on this machine (`dir`, `file`, `for`, `project`,
  `organisation`, and `error` when it no longer resolves). Additive.
- `antler config get <key> --json`: new; the value at that key in the user's
  `config.json`, alone, as a JSON document. Additive.
- `antler pack list --json`: new; one row per installed pack (`name`,
  `source` git/file/path, `origin`, `version`, `installed`, `dir`,
  `marketplace`, `plugins`, `profiles`, `behind` and `fetched` for a git pack,
  `error`), then one `"path"` row per profile directory read with no manifest.
  A git row's `origin` never carries the URL's user name or password, whatever
  the install record holds.
- `antler context --list --json`: gains `"packs"`, the same rows as `antler
  pack list --json`. Additive.
- `antler context --list --json`: `organisations[].trace` (`"none"` or
  `"tracked"`, effective, so an undeclared trace reads `"none"`),
  `projects[].trace`, `projects[].location` (`"profile"` or `"central"`),
  `markers[].trace` (`""` when the marker does not resolve), and a top-level
  `"deprecations"`, one line per profile still carrying a `projects` block,
  `[]` when none does. Additive.
- `antler __write-commands`: `mutatingFlags` gains `--tracked`
  (`antler context --init --tracked`). Additive.
- `antler context --list --json`: each `organisations[]` row gains
  `resolvable`, whether the organisation resolves (false for an overlay,
  which declares nothing, and for a chain that does not build).
  `install.sh` and `doctor.sh` read it rather than working it out again.
  Additive.
- `antler context --list --json`: each `projects[]` entry gains `also`, the
  further organisations the project binds, always present (`[]` when none).
  `projects[].trace` is now the strictest over every bound organisation and
  each one's lineage, where it was the primary's alone. Additive.
- `antler context --list --json`: each `projects[]` row gains `skills`, a
  list of `{"plugin", "marketplace"}` -- each skill plugin install.sh may
  enable in the project's clones and the pack it comes from; `[]` when none,
  never null. Each listed skill that may not load is a line in `warnings`.
  Additive.
- `antler context --list --json`: each `organisations[]` row gains
  `crossPack`, each organisation plugin from outside that organisation's
  pack that install.sh enables in its clones through its lineage:
  `{plugin, pack, source, through, extends, throughPack}`, where `through
  extends extends` is the link that leaves the organisation's own pack
  `throughPack`. `source` is `pack` (from `pack`), `profiles` or
  `profile-path`, the last two with `pack` empty: an organisation no pack
  declares, whose plugin install.sh takes from the checkout. `[]` when
  none, never null; doctor.sh reads it. Additive.
- `antler context --list --json`: each `organisations[]` row gains
  `plugin`, where install.sh and doctor.sh take `org-<name>` from:
  `{"marketplace": "<pack>"}` for an organisation a pack declares and ships
  the plugin for, `"checkout"` only for an organisation no pack declares,
  and `null` for one a pack declares that gets none. Always present. The
  scripts read it and nothing else, so an antler that does not emit it
  enables no organisation plugin at all. Additive.
- `antler context --list --json` gains a top-level `setAside`: one
  `{"project", "organisation", "roots"}` per pack project not read because
  its pack does not declare its primary, so the scripts can check its
  clones for a plugin an older install enabled there. `[]` when none, never
  null. Additive.
- `antler context --list --json`: each `projects[]` row gains `alsoEnabled`,
  the part of `also` whose organisation plugins install.sh and doctor.sh
  enable in the project's clones: all of it for your own project config,
  and for a pack's project only the organisations that pack declares. `[]`
  when none, never null; each organisation left out is a line in
  `warnings`. The scripts read it in place of `also`, so an antler that
  does not emit it enables the primary only. Additive.
- `antler auth list --json`: each `credentials[]` row gains `organisation`,
  the first bound organisation whose roles use it (`""` for an `--all` row
  no bound organisation uses). With several bound organisations the rows
  are ordered by bound organisation, the primary's first. Additive.
- `antler issues`, `antler mine`, `antler pr list` and `antler log`, under
  the new `--all-orgs`, emit one wrapper document:
  `{"organisations": [{"organisation", "primary", "result"}, ...]}`, one
  group per bound organisation, primary first. `result` is the
  organisation's own document (re-indented), so the parser for the command
  without `--all-orgs` reads it; rows inside keep their bare keys. A group
  that failed carries `error` instead of `result`, and so does an
  organisation the project declares in `also` that is not installed or does
  not resolve. A group the run skipped carries `skipped`, a sentence saying
  why (`fills no code role`, `source <s> read under <organisation>`), and
  neither `result` nor `error`. `log`'s `watching` in a group lists that
  organisation's own watches, so summing them counts each watch once.
  `--json-raw` with `--all-orgs` is refused. New.
- `antler status` and `status --json`: a watched `<path>#<n>` on a source
  that fills the issues role and not the code role -- a GitHub tracker
  beside another code host, in any setup, one organisation included -- is
  labelled as the issue it is (`label` is `o/r#5`, where it was
  `PR #5 · o/r`). A GitLab issue on another bound organisation's tracker is
  labelled the same way. A value change, not a shape change.
- `antler config` and `antler config --json`: when the resolved project's
  board -- your `config.json`'s `projects.<name>.tui`, or the project
  config's `tui` -- states `sections` or `refetchMinutes`, the effective view
  shows that value under `tui`, as written, in place of your global one: the
  board `antler tui` will draw. `theme` and `mouse` stay your own. With no
  project layer stating either key the output is unchanged. Additive as
  well as a value change: when a project layer supplies `sections` or
  `refetchMinutes` and your own file had no `tui` block, a top-level `tui`
  key appears that was absent before; when your `tui` block lacked that key,
  `tui.sections` or `tui.refetchMinutes` appears inside it.

### Behaviour

- A profile on `$ANTLER_PROFILE_PATH` that claims a credential key another
  profile or pack already uses at a different host is no longer read; `antler
  context` names both claims. It used to load with a warning, and the key's token
  went to whichever host was read last. The same key at the same host still loads.
- A profile on `$ANTLER_PROFILE_PATH` whose `projects` block names an
  organisation that profile does not declare -- or one a profile or pack
  read before it already declares, whose name it re-declares -- has that
  block refused, with a
  warning naming it; the profile's sources and organisations still load. A
  block there could otherwise choose the roots where `./install.sh` enables
  another organisation's plugin.
- `install.sh` and `doctor.sh` never take the checkout's `plugins/org-<o>` for
  an organisation a pack declares. They used to fall back to it whoever
  declared the organisation, so a pack declaring an organisation and
  shipping no plugin for it -- with another pack's organisation extending
  it, or re-declaring the name of one your profiles declare -- had the
  checkout's confidential skills load in roots the pack chose, unnamed at
  its gate. Such an organisation now gets no plugin; `install.sh` says so as
  skipped, `doctor.sh` as `info`, and a clone still enabling the checkout's
  copy for it is reported as a leftover. An organisation no pack declares
  keeps the checkout's, as before. The pack gate's crossing lines follow the
  same answer, so a pack's organisation shadowed on `$ANTLER_PROFILE_PATH`
  is named as that pack's.
- `install.sh` enables a project's skill plugins (a central project config's
  `skills`) at local scope in the project's clones -- its roots and the
  clones pinned to it -- from the pack antler names in
  `projects[].skills`, with the same states as an organisation plugin:
  under `trace: tracked` one committed in the clone's
  `.claude/settings.json` counts as enabled. `doctor.sh` warns where one is
  missing, and where a clone still enables a `project-*` plugin from one of
  this toolchain's packs that no project of the clone names any more -- or
  from another of its packs beside the one antler names, which loads the
  skills twice -- with the command to remove it; `install.sh` says so and
  never removes it. `install.sh --uninstall` removes what `install.sh`
  enabled; a leftover is said, never removed, by `--uninstall` too.
  A project whose primary organisation does not resolve gets no skills in
  `projects[].skills`, and a warning naming each one.

- `antler pack add` and `antler pack update` refuse a pack whose
  `projects/*.json` names, as its primary, an organisation the pack does not
  declare itself, and one whose profile `projects` block names such an
  organisation -- it used to be enough that anything installed declared
  it. An organisation's own pack decides what loads in its clones, and a
  project's roots are where its primary's plugin loads. A pack installed
  before this has such a project set aside where it is read, with a
  warning, so `install.sh` enables nothing for it -- and since its clones
  may still enable the other organisation's plugin from an install before
  the rule, both scripts check them (`setAside`): that plugin is said, and
  `install.sh --uninstall` removes it. A pack's project may
  still bind another pack's organisation under `also`, for reads, but its
  plugins are no longer enabled in that project's clones, and the gate's
  summary says so.

- `antler pack add` and `antler pack update` name each organisation plugin
  from outside the pack that its projects will enable through `extends`:
  `project <p> enables org-<parent> from pack <other> in <roots>  (through
  <child> extends <parent>)`, or, for a parent no pack declares, `from your
  profiles` or `from $ANTLER_PROFILE_PATH`, `wherever ./install.sh finds that
  plugin in its checkout`. It is part of the summary the yes approves, and
  an update says one that starts or stops as `+`/`- enables` among its
  changes. A lineage inside the pack adds nothing. A binding's "will not
  enable" sentence no longer names a plugin such a line enables. `doctor.sh`
  says the same as an `info` line for each clone on this machine.

- `doctor.sh` warns about an organisation plugin still enabled at local scope in a
  clone where nothing it resolves to binds that organisation any more, and prints
  the command that removes it; `install.sh` says it and leaves it enabled.
- A value of the wrong type in your own `tui` block is refused in a sentence
  about your file (`tui: "refetchMinutes" is a string; …`) rather than Go's
  decoder's. A `projects.<name>` entry holding `"tui": null` is not reported as
  having set a board. `antler tui`'s refusals name an organisation exactly as
  its start-up refusals do.
- `antler tui`'s `a` (assign to yourself) assigns through the tracker the issue is
  on -- GitLab and GitHub included -- where it only knew Jira's request and
  refused every other tracker; on Jira Cloud it now names you by account id, as
  `antler issue assign --me` does.
- `antler tui`'s write-failure text no longer starts with "cannot write to
  Jira:": a failed assign now reports the issue tracker's own refusal, as
  `antler issue assign` does, and the help screen's "Writing (Jira)" heading is
  "Writing (issues)".
- `antler show <repo>/<pr-id>` reads that pull request, as its help always said;
  it used to refuse the form. `antler log watch`/`ping` of a `<repo>/<pr-id>` or
  a bare PR id store the same key whether the project binds one organisation or
  several. With one, a path holding a slash used to lose its first segments -- a
  GitLab group, a GitHub owner (`owner/repo`) -- and a bare id's repository was
  stored behind an empty project, so such a key named no repository and could
  not be read. An entry stored that way is removed by typing what was watched
  again: `unwatch`/`unping` drop it, and `watch`/`ping` replace it.
- A key given in a flag -- `issue create --parent`/`--related-to`, `issue link
  --remove`, `antler tui --issue`/`--pr` -- is routed like a positional key: a
  `<source>:<key>` ref naming the acting organisation's source is that source's
  key, a bare key two bound trackers could hold is refused naming both refs, and
  a key of another organisation is refused naming `--for` rather than sent to the
  acting one. With one organisation a bare key is unchanged.
- `antler log` reads a GitLab or GitHub tracker's worklist -- your open issues,
  newest first, through the tracker's own assignee filter -- where it used to
  refuse any tracker that does not speak JQL. On Jira it sends the same JQL as
  before. The `antler tui` notifications section no longer needs a JQL tracker
  either; it still needs a code host whose activity feed antler reads.
- `antler status` shows "my open issues" for a GitLab or GitHub tracker, asked
  the same way as `antler log`'s worklist. It used to send JQL, be refused, and
  leave the section out without a word. On Jira it sends the same JQL as before.
- A GitHub tracker's issue listing is asked for newest-updated first
  (`sort=updated&direction=desc`) whenever the listing is ordered by `updated`:
  `antler log`'s and `antler status`'s worklist, `antler mine`, and `antler
  issues` under its default `--sort updated`. GitHub answers in creation order
  otherwise, so a limited listing could drop the issue updated most recently.
  Any other `--sort` is still not sent to GitHub.
- **A write in `antler tui` that reaches an organisation other than the
  project's primary prints the `target:` line** in its confirmation, as the
  command line does: on a row read from another bound organisation, and on a
  section with no `from` in a run `--for` narrowed to one. It used to carry
  no such line, even under `--for`. A write to the primary is unchanged.
- **A command `antler tui` hands over for another organisation's row ends in
  `--for <organisation>`** -- the `no write here:` and `read-only:` hints,
  and `y` copying either -- so pasting it reaches the entity the row shows.
  So does one for a row the acting organisation answers (a section with no
  `from`, or a notifications row read from it) when `--for` narrowed the run
  to an organisation other than the project's primary: pasted where nothing
  narrows it, it used to reach the primary's entity of the same id.
  In a run nothing narrowed, the acting organisation's rows hand over the
  same command as before.
- `projects.<name>.settings.tui` is still set aside, and its warning now says
  where a project's board goes: `a project's board is written as
  projects.<name>.tui, beside settings rather than inside it`.
- The warning for a `projects` entry key `antler` does not read, in `antler
  context --list` and in `antler config set`'s refusal, now names `"roots"`,
  `"settings"` and `"tui"` as the keys an entry takes.
- The warning for a `projects.<name>` entry no profile or project config
  declares names the keys the entry holds -- any of `roots`, `settings` and
  `tui` -- where an entry holding only `tui` was reported as `roots set`.
- A project config at schema 3.1 to 3.3 carrying `tui` is refused with `a
  project's board is read from schema 3.4; write "schema": "3.4"`, where it
  said the board was not read from a project config at all.

- **Project config schema 3.3: a project can bind several organisations.**
  `"organisations": {"primary": "<o>", "also": ["<o2>"]}` binds `<o2>` as
  read-only unless named; the primary still answers every unqualified
  command and takes every write. A non-empty `also` below 3.3 is refused,
  and an `antler` that reads only up to 3.2 ignores `also` with a warning and
  binds the primary alone. A repository's `.antler/project.json` may only
  name installed, resolving, `tracked` organisations there; `config.json`
  cannot add one. A project config naming an organisation that holds a `|`,
  as primary or in `also`, is refused, as a profile declaring one already
  was. See `docs/configuration.md`, "A project binding several
  organisations".
- **A bare key two bound organisations could claim, or only a non-primary
  one could, is refused**, listing every candidate ref; a claim is decided
  from configuration alone and reads no credential. Every command taking a
  key also takes a `<source>:<local>` ref, and **`<source>:#<n>`** is now an
  issue ref (it was refused, though `antler` already printed that spelling).
- **A ref naming a source no bound organisation uses is refused**, in every
  setup, one organisation included. `antler show <source>:<key>` used to
  read `<key>` from the acting source whatever the prefix said; `antler log`
  now skips such a watched ref, saying `antler: skipping watched <ref>
  (source <s> is not bound here)`, instead of reading it from the acting
  source. `log unwatch` and `log unping` still remove one.
- **`--for <organisation>` inside a project that binds it narrows** the run
  to that organisation, keeping the project, its settings and its marker,
  where it used to leave the project. `$ANTLER_PROJECT` and markers never
  narrow, and `context --init` under a narrowed run is refused.
- **A write routed to a non-primary organisation prints a `target:` line**
  naming the organisation, its source and host, before it asks, in the
  `--dry-run` and `--yes` paths too. A write to the primary is unchanged.
- `issue link` between two organisations' issues is refused before any
  request.
- `--all-orgs` on `issues`, `mine`, `pr list` and `log` reads every bound
  organisation in turn, each in its own block with rows carrying refs. The
  exit code is non-zero when any organisation failed, and 3 when any was
  unreachable -- not necessarily the first failure's. An organisation filling
  no role the command reads, or whose source and scope (its project, its
  repositories) an earlier block already read, is
  skipped rather than failed. `--repo`, `--project`, `--assignee` and
  `--reviewer` are refused with it, since they would send one server's names
  to every bound host; `--for <organisation>` scopes such a run.
- `antler context` adds a `bound` line and a block per other bound
  organisation, and `auth list`, `test`, `setup` and `migrate` cover every
  bound organisation's credentials, the primary's first. A setup binding one
  organisation prints what it did, except that every line naming the scope
  -- the empty-scope line, the `N credential(s) outside ... skipped` footer
  and an `--all` row's `(outside ...)` marker -- now says "the resolved
  organisation or project".
- `./install.sh` enables `org-<organisation>` for every bound organisation
  that resolves, and its ancestors, in the project's clones. It now prints a
  `skipped org-<o> in <root>  (...)` line for an organisation it will not
  enable because it is not declared or does not resolve -- a primary
  included, which it used to skip silently. One no installed profile
  declares reads `(no installed profile declares organisation <o>)`, in
  `doctor.sh` too, whether the project binds it as primary or under `also`.
- The pack gate's `changes since` lists a change to an organisation's
  declared roles as `~ organisation <o>  roles issues=a code=b -> issues=c
  code=b`, and a re-parent as `~ organisation <o>  extends a -> b`; a new
  organisation says `+ organisation <o>  extends p` (with `, trace tracked`
  when both apply). An update that changes only an organisation's roles used
  to show nothing for it. A project added or removed with `also`
  organisations says `also [..]` after its roots.
- The pack gate warns, for each project of the pack binding an organisation
  the pack does not declare (primary or `also`), naming its sources and
  hosts, the roots they will be read in and the `org-<o>` plugins
  `./install.sh` will enable there.
- A profile spelling `"schema"` as `"3.0"` has unknown keys refused; one still
  spelling it as an integer has them ignored with a warning in `antler
  context`. Re-import a shipped profile with `antler profile import --force
  <file>` (or `./install.sh --force`) to pick up the strict form -- **but only
  once every checkout whose `bin/antler` is on PATH is rebuilt from this
  release**. An `antler` built before it decodes `schema` as a number and
  stops on a `"3.0"` profile, for every command: `antler __write-commands`
  included, so the write guard fails closed.
- `antler context --init` records the clone it pins so `./install.sh` can
  enable its organisation's skills there; a clone pinned before this release
  is recorded by running `antler context --init` in it again. Run again with
  the selection already pinned, it also excludes a marker that was written by
  hand and never excluded.
- **A source's `host`, `kind`, `credentialKey` and `contract` holding a
  character that is not printable are refused at parse**, at every schema
  (`source "s" host "h\ax" holds a character that is not printable`), as a
  declared name already was: `antler context` prints them on a role row. A
  profile that loaded before can stop loading, naming the source and field.
- A first `antler pack add` names, before it asks, every installed
  organisation outside the pack that extends one of its organisations: one
  whose parent the pack takes over (`its roles and defaults will follow this
  pack's`), and one that does not resolve now and will through the pack
  (`it will resolve again through this pack`), each with the organisation
  plugins `./install.sh` will then enable in its clones.
- `antler profile import --force` and `antler profile remove` refuse to leave
  an installed organisation unresolvable -- its parent renamed, dropped or
  re-parented -- naming each one, its file and why. Neither asks before it
  writes, so a refusal is the only way to say it first; import the re-pointed
  child alongside its parent, or remove the child first.
- An organisation extending a broken one is refused naming the root cause
  (`organisation "grand" extends "kid", which does not resolve: <root
  cause>`), and `organisation "<o>" does not resolve: <reason>` no longer
  repeats `; <o> does not resolve` at its end. A repository's
  `.antler/project.json` naming a broken organisation is refused as that,
  not as "not installed here". `antler config --for <broken>` still exits 0
  with an empty view, as for an unknown organisation, and now says why on
  stderr.
- **An organisation name holding a `|` is refused at parse**, as is an
  `extends` or a project's `organisation` naming one: it reaches
  `install.sh`'s and `doctor.sh`'s `|`-separated lines. An integer-schema
  entry carrying only `extends` is refused saying `extends` is ignored at
  that schema, and `extends: "org:"` as naming no organisation.
- `./install.sh` enables nothing in the clones of an organisation whose
  chain does not resolve -- not even its own `org-<organisation>`, which it
  used to -- and `./doctor.sh` warns about each such clone instead.
- The pack gate lists, under `reaches`, every source a pack's organisations
  use but the pack does not declare -- inherited through `extends` or named in
  their own `roles` -- with its host, credential key and the organisation and
  file it comes from. An update or removal says, in a `warning:` line before it
  asks, which installed organisation outside the pack extends one of its
  organisations, and whether that organisation will stop resolving.
- **Profile schema 3.1.** A profile at `"3.1"` may declare an organisation's
  `trace`; one at `"3.0"` still loads, and has `trace` refused as unknown. An
  `antler` that reads only up to 3.0 loads a `"3.1"` profile as a higher
  minor, warning that `trace` is ignored, so every organisation reads as
  `none` there.
- **Profile keys spelt in another case, and keys repeated in one object, are
  refused at every schema** -- the integer spelling included, which otherwise
  only warns about an unknown key. Go's decoder folds case, so `"Trace"` was
  read while a warning would have called it ignored, and a repeated key was
  applied from its last copy while a reader saw the first. **A declared name
  holding a character that is not printable is refused too** -- a profile's
  own name, a source, organisation or project name, or a name a role or
  project refers to -- and so is a marker whose `for` holds one. A profile
  that loaded before can therefore stop loading, naming the key or the name.
- **`config.json`'s `projects.<name>.settings` is applied** where it used to
  be ignored with a warning: it overrides the project's own settings key by
  key, above the project's file and below a clone's marker, and `antler
  context` names it on a `settings` line. `antler config set
  projects.<name>.settings.<kind>.<key>` is no longer refused. A `settings`
  there that is not sections of objects is set aside whole, and a `tui`
  section inside one is set aside, each with a warning naming the entry
  (`projects.<name>.settings is ignored, because ...`); `antler config set`
  refuses to write either.
- **A repository's `.antler/project.json` is read, and refused unless it may
  be used**: under a `trace: none` organisation (every undeclared one), when
  it names an organisation not installed, when it would bind a known project
  to another organisation, when it would move a directory your `roots` or
  your own untracked marker placed, and when it carries `sources`, `host`,
  `hosts`, `credentialKey`, `contract` or `trace` anywhere. A refused file is
  an error where it would be used and a warning where another selection
  wins; it is never replaced by a central copy. Its refusal, and the
  deprecation line for a profile's `projects` block, name the projects
  directory antler reads -- `$XDG_CONFIG_HOME/antler/projects/` when that
  is set -- and a refused file whose name is also an installed
  organisation's says `org:<name>` reaches the organisation.
- **A `.antler.json` git tracks may not move a placed clone either.** A
  marker committed to the repository that selects another project or
  organisation than your `roots` or your own untracked marker above the
  clone placed it in is refused, with the same message as a repository
  file; your own untracked marker still overrides a placement, as it always
  has.
- **A marker is read only as a small regular file.** `.antler.json` (and
  `.atl.json`) as a symbolic link -- to a regular file or not -- a FIFO, a
  device or anything over 64 KiB is refused by name, with `antler context
  --clear` as the remedy, where it used to be followed and read whole (a
  committed link to `/dev/zero` exhausted memory in every command run in
  the clone). `antler context --init` refuses to write a marker that is a
  hard link under `--force`, and a plain `--init` over a `--tracked` marker
  sets it back to mode 0600.
- `./doctor.sh` fails on `.antler/`, `.antler.json` or `.atl.json` committed
  to a clone of a `trace: none` project, and on a committed
  `.claude/settings.json` or `.claude/settings.local.json` enabling one of
  this toolchain's `org-*` or `project-*` plugins there. Under `trace:
  tracked`, a plugin the clone's committed `.claude/settings.json` enables
  counts as enabled, and `./install.sh` does not enable it again locally.
  Both scripts read a clone's `.claude/settings.json` and
  `.claude/settings.local.json` only as a regular file of at most 1 MiB --
  a symbolic link, a FIFO or a device there reads as enabling nothing -- and
  `doctor.sh`'s "is not git-ignored" check runs in the clone it names even
  under an exported `GIT_DIR`.
- `antler pack add`/`update` read a pack's `projects/*.json` as project
  configs, refusing a pack that declares one project twice or one another
  pack declares, and show an organisation's `trace: tracked`, and any change
  to it, in the summary. A pack shipping a project you define in
  `~/.config/antler/projects/` installs with a warning naming both files:
  yours wins.
- `antler config set|get|unset`: edit `~/.config/antler/config.json` by key;
  a change antler would not load is refused and nothing is written.
- `antler pack add/update/list/remove`: install organisation profiles and
  skills as a versioned pack from git or a `.zip`/`.tar.gz`, validated before
  the swap and confirmed like a write; a credential key claimed by two hosts
  is refused, and `antler profile import` now refuses it too.
- `antler issues --sort <name>` on a GitHub tracker sends `created` and
  `updated` (newest first) and refuses every other name, as a GitLab tracker
  does for the names it has not got; it used to send nothing for them and print
  the list under a title claiming an order GitHub was never asked for.
- A `pack update`'s summary names, on each descendant organisation's warning
  line, the projects that organisation serves and their roots.
- `./install.sh` and `./doctor.sh` say a project plugin left enabled from a
  marketplace Claude Code no longer has -- what a removed pack leaves -- on
  every run, where they said it once, on the run before the marketplace went.

### Added

- **The orchestrator and its PR review routine**:
  `/antler-orchestrator on [org] | off | status | now | review <repo> <id> |
  approve`, a mod command for the person, never an agent. `on` makes one
  session per machine the orchestrator; on a timer it finds the pull requests
  waiting on you, has a fresh reviewer and a fresh verifier agent review each
  (held to read-only by a gate), and queues every review as one chain in that
  session's write queue. Nothing is posted before you approve it there. `on`
  reviews the repository of the clone it runs in, a `reviewClones` entry wins
  over that clone, and the first pass starts at once. A row under the queue's
  strip says what it is doing, and each review's start and end appear in the
  session's transcript. Settings are in the plugin's config menu; state lives
  in `~/.local/state/antler/review/`, outside every repository. See
  `docs/orchestrator.md`.
- **A routine chain in the write queue** can be partly struck or dismissed:
  `/antler-strike <id>.<n> <reason>` strikes one step and leaves the rest
  waiting, and `/antler-dismiss <id>` denies the chain without asking for
  rework. The `/antler-queue` dialog offers both. Neither applies to an agent's
  write. Before it sends, such a chain re-reads the head it was written
  against and makes every dry run again; if anything moved, nothing is sent.
- **Write cards**: under each queued `mcp__antler__*` write tool call, a card
  shows the fields the call files, its number and how it ended (waiting, sent,
  failed, denied or removed), with one section per step for a chain. The
  replies of `/antler-approve`, `/antler-approve-all`, `/antler-deny` and
  `/antler-deny-all` draw the same card. The `[antler-queue]` result message
  is drawn as a short card with one line per decided write, and the agent
  still receives the full message.
- `request_writes` takes `{"tool": "<write tool>", "args": {…}}` entries as
  well as `antler …` lines, mixed in one chain, each built and checked as that
  tool's own call is. Its answer shows each step's dry run, labelled as a
  single write's answer is.

- Schema 3.5: a central project config's `skills`, its own
  `project-<project>` skill plugins, enabled at local scope in its clones
  from a pack declaring its primary organisation -- and only when the
  project config is your own or that same pack's, so one pack cannot aim
  another's skill at roots it chose. A repository's own project config may
  not list skills, at any schema. `antler context --list` shows each
  project's skills and warns of each that may not load.
- **A project's own `antler tui` board** (project config schema 3.4): `"tui":
  {"sections": [...], "refetchMinutes": N}` in a project config. `antler
  tui` takes its board from the project resolved where it starts, first match
  wins, and `sections` and `refetchMinutes` are each chosen on their own: your
  `config.json`'s `projects.<name>.tui`, then the project config's `tui`,
  then your global `tui`, then the built-ins. In a project layer
  `refetchMinutes: 0` means no timer in that project, and absent falls
  through. `theme` and `mouse` in a project config's `tui` are refused by
  name; they stay personal. A section from a project layer is written, so
  one that cannot be expressed refuses at start, and the refusal ends with
  `This board is from <layer>.`. An `antler` that reads only up to 3.3
  ignores a project config's `tui` with a warning and draws your own board.
  At a newer minor, an unknown key directly under `tui` is ignored with a
  warning, and an unknown key inside a section loads but refuses that
  section by title when `antler tui` starts. See `docs/configuration.md`,
  "Where the board comes from".
- **`config.json`'s `projects.<name>.tui`**: your own board for one project,
  above the project's. A malformed one is set aside with a warning and every
  other command runs; `antler tui` started in that project refuses, naming
  it, rather than draw a board you did not write. `antler config set`
  refuses a value there that `antler tui` would refuse.
- **`from` on a `tui` section** names a bound organisation for that section
  to read; its tab reads `<title> @<organisation>`. A `from` naming an
  organisation the project does not bind, one that does not resolve, or any
  `from` with no project resolved is refused by the section's title before
  that organisation's adapters are built or its credential read; so is a
  qualified one, one on a notifications section, and one whose organisation
  does not fill the section's role or cannot express it. Without `from`, a
  section reads the organisation acting this run. See
  `docs/configuration.md`, "Reading another organisation: `from`".
- **`antler tui` shows another bound organisation's rows and acts on them
  through that organisation**: a `from` section's rows, and a notifications
  section's rows from a watch on another bound organisation's source. Such a
  notifications row is labelled with its ref.
  Opening one, `o`, and every write on one go to that organisation's host;
  the cache keeps each organisation's entries apart. An organisation the
  notifications section cannot open is said in the section's notes, and its
  rows are still dropped and counted there.
- **`extends`** (profile schema 3.2): `"extends": "<parent>"` on an
  organisation inherits the parent's roles (per role), defaults (section by
  section and key by key, one level deep -- a map value such as `jira.fields`
  is replaced whole), overlays, `alwaysShowFields` and organisation skills
  (`./install.sh` enables `org-<parent>` in the child's clones, at local
  scope), and never its `trace`, projects or description. A child is tracked
  only when it and every ancestor declare `tracked`. A parent nothing
  declares, a cycle, or more than four ancestors refuses that organisation
  and its descendants by name, and is refused at `antler profile import`,
  `pack add` and `pack update`; every other organisation keeps working.
  `antler context` prints an `extends` line and marks an inherited role row
  `(from <org>)`; `context --list` ends a row with `extends <parent>` and
  `(does not resolve)`. **An `antler` that reads only 3.1 drops `extends`
  with a warning and judges the entry without it**: an entry with only
  `extends` refuses the whole profile there (stopping every command for a
  profile in your own directory, skipping the whole pack for a pack's), one
  with `extends` and `defaults` but no roles becomes an overlay on an
  undeclared organisation, and one with roles inherits nothing -- so one
  declaring `trace: "tracked"` under a parent that is `none` reads as
  `tracked` there, where this release reads it as `none`. A pack carrying
  such an entry should declare `"requires": {"schema": "3.2"}`, so an older
  `antler` refuses the pack rather than relaxing the rail. Rebuild every
  checkout whose `bin/antler` is on PATH from this release before importing
  a `"3.2"` profile that uses `extends`. See `docs/configuration.md`, "An
  organisation that extends another".
- **Project configs** (schema 3.1): one project per file -- `schema`,
  `name`, `organisations.primary`, `roots`, `settings` -- in
  `~/.config/antler/projects/<name>.json`, a pack's `projects/`, or, for a
  `trace: tracked` organisation, a clone's committed `.antler/project.json`,
  which resolution rule 3 finds beside `.antler.json`. Whole-file
  precedence: the repository's file over a central one, your own directory
  over every pack's, any project config over a profile's `projects` block.
  `antler context` names the file in play on a `config` line. See
  `docs/configuration.md`, "Project configs".
- **`trace`** on an organisation, `"none"` (the default) or `"tracked"`,
  declared only in that organisation's own profile; `antler context` prints
  `trace tracked` when it applies. `antler context --init --tracked` writes
  a marker meant to be committed, and is refused under `none`. See
  `docs/configuration.md`, "Trace".
- `antler tui`: an issue's screen gains a `History` row and a pull request's an
  `Activity` row, drawn as `antler issue history` and `antler pr activity`
  print them, and fetched only when opened. No `--json` change.
- `antler issue history <KEY>` and `antler pr commits <id>`, each with `--json`
  (#270).
- `antler pr create --draft` and `antler pr edit --remove-reviewer` (#217,
  #218, #272).
- `antler issue create --parent <ref>` on GitHub files a sub-issue (#274).
- `antler spaces --type global|personal|all`; `spaces` now follows
  Confluence's paging up to `-n` (#209, #275).
- `"tui": {"mouse": false}` -- the TUI turns mouse reporting on by default, so
  the wheel scrolls the pane under the pointer (#233, #276).
- `antler profile list|show|import|remove` (#258).
- `antler comment edit <pr> <commentId> [-m text] [--blocker|--normal]`
  rewrites a comment you posted, on Bitbucket (#211). A shared write: it
  prompts, and `--dry-run` prints the request.
- `antler issue <KEY> --all-fields`: every custom field with a value, by name
  and id (Jira; #216). `--json` is a list of `{id, name, value}`.
- `antler page attachments <id>` and `antler page attachment-get <id>`:
  a Confluence page's attachments, downloaded the way an issue's are (#225).
- `antler context --init` pins a clone to an organisation as well as a
  project, chosen with `--for`; `antler context --clear` removes the pin. The
  marker's field is now `for`; `project` is still read (#273).

### Changed

- **The status band is gone.** The mod no longer draws the branch's ticket and
  pull request above the prompt or toasts what `antler log` reports. It is now
  the write queue (and the orchestrator); `docs/status-band.md` is replaced by
  `docs/write-queue.md`.
- A `shared` write with a dry run that is queued from a linked git worktree is
  stored with the repository's main working tree when the same dry run gives
  exactly the same output there, so it can still be approved after the
  worktree is removed. A write whose stored directory no longer exists fails
  `NOT SENT` and names that directory.
- The write guard no longer asks about a `--help` or `--dry-run` line that ends
  in `2>&1` or `2>/dev/null`.

- **A profile's `projects` block is deprecated.** It still loads under every
  3.x schema; `antler context --list` prints a `deprecated:` line for each
  profile carrying one. Move each project to a project config.
- `antler issue history` prints each change's stamp as a minute in your own
  zone, `2026-10-14 09:12`, where it printed the server's stamp cut to
  `2026-10-14T09:12:00` with its zone dropped. `antler tui`'s History and
  Activity panes print the same; `antler pr activity` keeps its RFC 3339
  stamp, which is the `--since` cursor. Text only: `--json`'s `when` is
  unchanged.
- `comment resolve`/`unresolve` also set the thread's `threadResolved`, so a
  reopened thread takes replies again (#212); their `--dry-run` line carries it.
- A write's `--field` takes a field's name as well as its id, resolved against
  the screen it is written to; `--field parent=KEY` is `--parent` (#213, #266,
  #214).
- **Organisation profiles are no longer compiled into the binary** (#258). A
  profile is configuration: install one with `antler profile import <file>`,
  or run `./install.sh`, which imports a checkout's `profiles/`. **An existing
  install must run `./install.sh` once after upgrading**, or `antler` knows no
  organisation. `antler context --list` now prints a profile's real file path
  where it printed `embedded:<name>.json`.
- A single-repo command with no `--repo` acts on the repository of the
  checkout it runs in, when that is a configured one (#202, #275).
- `antler log` prunes a moved ping only when stdout is a terminal (#253,
  #275).
- The write guard reads a quoted heredoc's body as prose (#199, #275).
- `antler issue history` (and the TUI's History row) prints every value whole.
  A field longer than sixty characters or of several lines goes under its own
  `field:` line as `from:` and `to:`; a GitLab note prints every line. Nothing
  is cut to sixty characters or marked `…` any more. Text output only; `--json`
  was always complete.
- `antler context --project` is gone; `--for` chooses what `--init` records
  (#273).
- **GitHub answers `pr list --mine`, `--reviewing` and `--reviewer`**, and an
  `antler tui` section stating `code.mine`, `code.reviewerMine` or
  `code.reviewer` starts on a GitHub organisation instead of refusing. They go
  through the repository-scoped search (`author:`, `review-requested:`),
  measured on api.github.com, and each hit is completed with a pull-request
  read. On GitHub a reviewer filter means a review still requested. `--json`
  is unchanged; `--json-raw` with one of them is refused as it is on GitLab.

## 2.23.0

The command was renamed from `atl` to `antler`. Every pre-rename name -- the
command, `ATL_*` variables, `~/.config/atl`, `.atl.json` -- is still read as a
fallback; see README.md, "Upgrading from `atl`".

## 2.22.0

The Go implementation replaced the Python one.

### `--json` shape changes

`--json` became a **normalised model** -- one shape per pull request, branch,
diff, comment, issue or field screen, the same on every host -- instead of the
server's own payload. That moved fields consumers read, among them:

| Was (server payload) | Is (model) |
|---|---|
| `fromRef.latestCommit` | `source.commit` |
| `state: "OPEN"` (upper case) | `state: "open"` (lower case) |
| `fields.updated` | `updated` |

It applies to the code-host reads (`pr`, `pr list`, `pr diff`, `pr comments`,
`branches`, `repos`, `reviewers`) and the issue-tracker reads (`issue`,
`issue comments`, `issue attachments`, `issue query`, `issues`, `mine`,
`issue fields`, `issue transition` with no target, `issue link --types`).

**`--json-raw` is the escape hatch**: it emits what `--json` emitted before
2.22.0, so a consumer that cannot move yet changes one flag.
