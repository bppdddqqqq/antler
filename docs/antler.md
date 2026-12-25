# `antler` — command reference

Every `antler` command: what it reads, what it writes, and how it decides.
`antler` works over the Jira, Confluence, Bitbucket, GitLab, GitHub and Jenkins
sources the active organisation's profile names — Atlassian Cloud, github.com,
gitlab.com, or a company's own Data Center or self-managed servers. It is one
binary with no runtime dependencies.

Mostly reads; the writes are enumerated below and all confirm first.

- Tool: the `antler` on your PATH — from Homebrew, a release archive or `go
  install`, or built in a checkout by `./dev/build-go.sh` (as `bin/antler`,
  which is not committed).
- Agent skills: `skills/antler/` (the tool) and `plugins/org-<name>/` (one
  organisation's skills, enabled per clone) for Claude Code; `AGENTS.md` for
  every other harness
- Config: `config/antler/config.example.json` → `~/.config/antler/config.json`

See the [README](../README.md) for installing antler and storing the tokens.

## Config

`~/.config/antler/config.json` remembers the Jira project and the Bitbucket repos
that repo-scoped commands act on (a GitLab organisation keeps its projects
under a `gitlab` section instead, and one list serves all three of its roles --
see [GitLab: one source, three roles](#gitlab-one-source-three-roles)):

```json
{
  "jira":      { "project": "PROJ", "fields": { "acceptance_criteria": "customfield_10007" } },
  "bitbucket": { "project": "ACME", "repos": ["acme-web", "acme-mock-server"] },
  "output":    { "pretty": "auto" }
}
```

`antler pr list` and `antler branches` therefore cover **both repos at once**. Add a repo to
the list to have it included everywhere; use `--repo <slug>` (repeatable) for a
one-off. `antler repos` lists every repo in the project and marks the remembered ones.

Those values come from the active organisation's **profile**, not from this
file, so `antler` works with no config present. `antler config --init` writes a
starter carrying only `defaultOrganisation` — the one thing no profile can
supply, saying which organisation is yours once more than one is installed —
never the resolved project key or repo list, which stay derived from the
profile so the file cannot go stale or leak a project's settings into a file
you might paste into a ticket. `--force` replaces an existing file with that
starter; it does not merge, so anything else the file held is gone. The shipped `config/antler/config.example.json`
seeds the same thing, plus your `reviewers` tags. It deliberately carries no
project key or repo list, because a seeded value there would override the
profile's rather than default to it. Point `$ANTLER_CONFIG` elsewhere to use a
different file.

### Editing it by key: `antler config set`, `get` and `unset`

```sh
antler config set tui.refetchMinutes 15        # a number
antler config set defaultOrganisation acme     # text
antler config set tui.theme.error.colour '"3"' # JSON-looking text, quoted to keep it text
antler config get tui                          # one key as your file has it
antler config unset tui.refetchMinutes
```

A **key** is a dotted path into the file -- `tui.refetchMinutes`,
`projects.<name>.roots`, `projects.<name>.settings.jira.project` -- and `set`
creates the objects on the way to it. A
list is set whole (`antler config set tui.sections '[...]'`), never one element
at a time. The first segment must be one antler reads: `defaultOrganisation`,
`defaultProject`, `approvalLog`, `tui`, `projects`, a source kind (`jira`,
`bitbucket`, `confluence`, `gitlab`, `github`, `jenkins`), `sources`,
`reviewers`, `notif` or `output`; anything else is refused by name.
`approvalLog` is the one boolean at the top: `true` switches on
[the approval log](#the-approval-log), and nothing else turns it on. Below the first segment, a key under `tui`
or `projects` is checked (next paragraphs), but a key under a source-kind
section or `sources`, `reviewers`, `notif` and `output` belongs to the
commands that read it and is **not** checked: `antler config set jira.projcet
X` is written, and is then ignored. `antler config` shows the effective value,
which is the way to confirm one took.

A **value** is read as JSON when it is valid JSON and as text otherwise, so
`15` is a number, `true` a boolean and `acme` a string. To store text that
reads as JSON, quote it: `'"123"'`.

`set` and `unset` write only a file antler would load, and **nothing is
written** when the result is refused:

- the decoder antler loads the file with refuses it -- an unknown key under
  `tui`, a value of the wrong type (which also says how to quote it, when
  quoting is the fix);
- or it gives a `projects` entry a key other than `roots`, `settings` and
  `tui`, which antler would load, set aside and only warn about in `antler
  context --list` (`projects.<name>.root` is refused, naming the key). A
  `projects.<name>.settings` that is not sections of objects, or a
  `projects.<name>.tui` that is not a board, is refused by the decoder,
  naming the entry;
- or `antler tui` would refuse it at start -- `tui.refetchMinutes` outside
  5..1440, a malformed `tui.sections` entry or two sharing a title, a
  `tui.theme` style that does not exist or a colour outside 0-15, and the same
  checks on every `projects.<name>.tui`, whichever project resolves where
  you run it.
  Whether a section's host can answer it is only known when `antler tui`
  starts, so that is still checked there.

A problem the file already had before the edit does not block it: it is
printed as `antler: warning: ...` and the edit goes ahead, so an unrelated key
can still be set. The file is written through a temporary file and a rename,
mode 0600, in a directory created 0700; every key the edit does not touch
keeps its place.

`get` prints **your file's** value, not the effective one: a key your file does
not set exits 1 and says so, even when a profile supplies it -- `antler config`
shows the effective view. `get --json` prints the value alone as a JSON
document.

### Which organisation resolved: `antler context`

```sh
antler context                      # which project and organisation, and why
antler context --list               # everything discovered, and the file each came from
antler context --json               # project, organisation, rule, placed, reason, repo; placed is true only for a marker, repository file or root; repo is the configured repository this checkout's origin names, or ""
antler --for widgets context --init # pin this clone to what resolved
antler --for widgets context --init --tracked   # ... with a marker meant to be committed
antler context --clear              # remove the pin
antler context --export widgets.antler   # all of that for another device, tokens included, NOT encrypted
```

`antler context` prints the project, the organisation and `because` -- which
of the resolution rules fired. Five more lines appear only when they apply,
so a setup with none of them reads as it always did:

- `bound         <primary> (primary), <other>, ...` -- right after
  `organisation`, when the project [binds several
  organisations](#a-project-binding-several-organisations); one that does
  not resolve is marked `(does not resolve)`. After the acting
  organisation's role rows, each other bound organisation gets a block of
  its own, headed `<organisation> -- read only unless a ref or --for names
  it`. Under a narrowing `--for`, `organisation` names the one acting.

- `extends       <parent> -> <grandparent>` -- right after `organisation`,
  when the organisation [extends another](configuration.md#an-organisation-that-extends-another):
  every organisation it inherits from, nearest first. A role row filled by
  one of them ends `  (from <organisation>)`; a row with no suffix is the
  organisation's own.
- `config        <file>` -- the [project config](configuration.md#project-configs)
  this run used, a pack's or your own `~/.config/antler/projects/<name>.json`
  or a clone's `.antler/project.json`. When a repository's file wins over a
  central one of the same name, a warning names the central file it did not use.
- `settings      projects.<name>.settings in <file>` -- your own
  `config.json` overrides that project's settings, key by key.
- `trace         tracked` -- every organisation the project binds, and every
  ancestor of each, declares
  [`trace: tracked`](configuration.md#trace), so its repositories may carry a
  committed marker or project config. No line means `none`.

`--list` ends with `searched for profiles in`: every directory on the profile
search path -- your own `~/.config/antler/profiles` (or `$XDG_CONFIG_HOME`'s),
each installed pack's `profiles/`, each `$ANTLER_PROFILE_PATH` entry -- each
marked as whose it is and `not there` when it does not exist. With no profile
found it then names the way out, the same lines every command that needs an
organisation ends with on such a machine:

```
antler: no profiles found on the search path, so there is nothing to act on
  connect your servers, a question at a time:  antler setup
  or install a profile you were given:         antler profile import <file>
  or start from one of antler's examples:      antler profile import /path/to/examples/profiles/github.json
  see where antler looked:                     antler context --list
```

The example line names `github.json` where it is, beside the running binary
(a release archive's `examples/profiles`, or a checkout's), as an absolute
path; a binary with no examples beside it leaves the line out. That is an
error, exit 1, from `whoami`, `mine`, `pr list`, `issue`, `log`,
`context`, `status` and every other command that reads a server, and from
`auth test`, `auth setup` and `auth add`; `config --init`, `auth list` and
`profile list` print the same next steps after their own output.

`--init` writes the clone's `.antler.json` and excludes it locally.
`--init --tracked` writes it at mode 0644 with no exclude line, meant to be
committed; it is refused without `--init`, and refused by name when the run is
`trace: none`. If an exclude line already hides the marker it says so and
leaves the line alone. A marker already there for the same selection is left
as it is, mode included, and only recorded; `--force` rewrites it, and then
sets the mode either way -- 0644 for `--tracked`, 0600 for a plain `--init`.
Neither writes through a symbolic link or a hard link in the marker's place.

`--list` prints every source, organisation and project, the file each came
from, and every recorded pinned clone. An organisation's roles column shows
its effective roles, inherited ones included; a row ends in `extends
<parent>` when it declares one, then `(does not resolve)` when its chain is
broken (a parent nothing declares, a cycle, or more than four ancestors --
each named on a `warning:` line, and any command resolving to it exits 1),
and a tracked organisation's row ends in `trace tracked`, and a profile still carrying a deprecated `projects` block
gets a `deprecated:` line naming its projects and where to move them;
`--list --json` carries the same as `trace` fields and a `deprecations`
array, and each organisation's `extends` (`""` for none) and `lineage`
(every ancestor, nearest first; `[]` for none and for a chain that does not
resolve) -- the field `./install.sh` reads to enable a parent's plugin in a
child's clones. A project binding further organisations ends its row with
`also <organisation>, ...`, and `--list --json` carries them as each
project's `also` (`[]` for none), the list `./install.sh` reads to enable
every bound organisation's plugin; its `trace` is the strictest over them
all. The listing is the machine's, not the directory's: a clone's own
`.antler/project.json` is never in it.

**To point `antler` at your own servers** — your own
Jira, GitLab or GitHub — see [configuration.md](configuration.md), which covers
the profile format, which contract fills which role, how an organisation is
chosen, and where a project key belongs when an organisation has several.

`jira.fields` pins a custom field to an id, keyed by its name lowercased with
spaces as underscores. It is only needed when discovery by name is wrong or
ambiguous: `antler issue` looks each always-shown field up by name through `GET /rest/api/2/field`
by default — custom-field ids differ per instance, so nothing is hardcoded — and
caches the name-to-id map in `~/.cache/antler/jira-fields-<source>.json` for a day,
one file per configured Jira source (`antler context --list` names them), so one
deployment's ids can never answer another's lookup. Delete that file to pick up
a field renamed on the server sooner.

`output.pretty` controls the colour in the human print — issue key, status by
workflow category, PR state, review verdicts, diff `+`/`-` lines and section
headers. `"auto"` (the default) colours only when stdout is a terminal and
`$NO_COLOR` is unset; `"always"` keeps it through a pipe, `"never"` turns it off
everywhere. `--json` output is never coloured. Only ANSI escapes are used — the
text itself stays ASCII, so it survives a paste into a ticket.

## Commands

Grouped by noun — `issue`, `pr`, `comment`, `log` — reads before writes within
each, with the auth/config, Confluence and terminal-UI commands that have no
noun of their own at the ends. `antler --help` opens with what antler is and,
when something resolved, `Acting for: <organisation>`, then lists the
top-level commands under eight headings -- Everyday (`status`, `log`, `mine`,
`show`, `tui`), Issues, Pull requests, Wiki, CI, Setup and configuration
(`setup` first), Agents and Other -- but within `antler issue --help` and
`antler pr --help` the verbs are in this same order.

```sh
# auth / config
antler whoami                        # check every credential, show the active configuration
antler config                        # effective config + its path
antler config --init                 # write a starter config
antler config set tui.refetchMinutes 15   # set one key in config.json; refused unless it loads
antler config get tui.refetchMinutes      # one key as config.json has it
antler config unset tui.refetchMinutes    # remove one key

# Jira: issue reads
antler issue PROJ-355                      # incl. an acceptance-criteria section; creator= when not the reporter
antler issue PROJ-355 --field Product      # any other field, by name or id; repeatable
antler issue PROJ-355 --pr                 # ids of the PRs whose branch or title names it
antler issue comments PROJ-355 -n 10      # the newest 10, oldest first; says how many older were left
antler issue history PROJ-355               # who assigned it, status moves, edits; oldest first
antler issue attachments PROJ-355          # what is attached, with ids and sizes
antler issue attachment-get PROJ-355 --all       # download them (see Attachments below)
antler issue query "project = PROJ AND status = Submitted ORDER BY updated DESC"
antler issues                              # the configured project, recent first
antler issues --sprint                     # only the open sprint
antler issues --assignee a.developer       # one person's issues
antler issues --unassigned                 # nobody's
antler issues --sprint --sort priority     # High first
antler mine                          # issues assigned to me, open only
antler mine --all                    # include Done
antler mine --status "In Progress"
antler mine --project PROJ

# Jira: issue writes — all prompt for confirmation; --dry-run previews without sending
antler issue fields                  # list issue types (read-only)
antler issue fields --type Defect    # what a Defect requires (read-only)
antler issue create --type Defect --summary "..." --description "..." \
                 --field customfield_10804="Example Product"
antler issue create --type Task --summary "..." --related-to PROJ-355    # repeatable
antler issue create --summary "..." --parent '#50'                      # GitHub: a sub-issue of #50
antler issue create --type Story --summary "..." --parent PROJ-12        # Jira: under epic PROJ-12 (Epic Link on DC)
antler issue create --summary "..." --parent '#42'                      # GitLab: a child Task of #42 (unmeasured)
antler issue create --type Task --summary "..." -d - < notes.md          # description from stdin
antler issue edit PROJ-355 -s "new summary" -d -     # description from stdin
antler issue edit PROJ-355 --add-label regression --remove-label triage
antler issue edit PROJ-355 --field customfield_10804="Example Product"
antler issue link --types                            # read-only: the configured link types
antler issue link ACME-1743 ACME-1744                # Relates, both ways
antler issue link ACME-440 ACME-1745 --type Blocks   # "440 blocks 1745"
antler issue link ACME-1743 --remove ACME-1744       # drop the link again
antler issue transition PROJ-355                     # read-only: list possible moves
antler issue transition PROJ-355 "Fix Done" --field description="..." \
                     --field customfield_10804="Example Product"
antler issue transition PROJ-355 "Won't Fix" --resolution "Won't Fix"
antler issue comment PROJ-355 -m "..."
antler issue assign PROJ-355 --me                    # or --to <user>, or --none
antler issue watch PROJ-355                          # --user <name> for someone else
antler issue unwatch PROJ-355
antler issue vote PROJ-355 / antler issue unvote PROJ-355
antler issue attach PROJ-355 tm.log dump.zip         # upload files (see Attachments below)

# Bitbucket: pr reads — all remembered repos unless --repo is given
antler pr list                       # open, drafts excluded
antler pr list --state draft         # drafts only
antler pr list --state draft+open    # everything unmerged and undeclined
antler pr list --state merged
antler pr list --state declined      # closed without merging
antler pr list --state closed        # merged + declined
antler pr list --state all
antler pr list --mine                # only PRs I authored
antler pr list --reviewing           # only PRs I am a reviewer on (see below)
antler pr list --reviewer b.dev      # ...or that someone else is
antler branches                      # newest commit first, with ahead/behind + open PR
antler branches -f ACME-1637         # substring filter
antler repos
antler reviewers                     # who can review here: login state + config tags
antler users developer               # directory search — confirm a login before using it
antler pr 823                        # + per-reviewer approvals and mergeability
antler pr 823 --no-merge-check       # skip the extra mergeability call
antler pr 823 --no-checks            # skip reading the head commit's CI checks
antler pr 823 --issue                # the issue key its branch (else title) names
antler pr diff 823                   # file list with +/- counts
antler pr diff 823 --full            # the whole diff WITH code (3 lines of context)
antler pr diff 823 --full --context 8 --max-lines 4000
antler pr diff 823 --file src/foo.ts # one file's code, with anchorable line numbers
antler pr comments 823               # threads, replies nested, resolved/blocker marked
antler pr comments 823 --unresolved  # only what still needs addressing
antler pr comments 823 --file src/foo.ts
antler pr activity 823               # every event, oldest first, then a cursor line
antler pr activity 823 --since 2026-10-09T10:03:00.000Z   # only what came after it
antler pr activity 823 --follow      # keep polling; never run it in an agent's foreground
antler pr commits 823                # the commits it would merge, oldest first
antler pr checks 823                 # what CI reported on its head commit, through the code host

# Bitbucket: pr writes — all prompt for confirmation; --dry-run previews without sending
antler pr approve 823
antler pr needs-work 823             # "request changes"
antler pr unapprove 823
antler pr comment 823 -m "looks good"
antler pr comment 823 -f src/foo.ts -l 56 -m "this leaks"          # inline, ADDED line
antler pr comment 823 -f src/foo.ts -l 18 --line-type REMOVED -m "why drop this?"
antler pr comment 823 -f src/foo.ts -l 40 --line-to 47 -m "this whole block"  # ranged
antler pr comment 823 --reply 681775 -m "agreed, fixed"
antler pr comment 823 -m - < review.md                             # body from stdin
antler pr merge 823 -m "merge message"
antler pr merge 823 --method squash   # GitHub: merge|squash|rebase, default the first the repo allows (the confirmation says which);
                                       # GitLab: merge|squash (rebase is not a merge there); without it nothing is sent and
                                       # the project decides; merge sends squash: false, which a project set to always
                                       # squash may override; refused by name on Bitbucket
antler pr create                     # from the current branch to the default branch
antler pr create --from feature/X --to master -t "ACME-1 title" --reviewer-group dev-all
antler pr create --reviewer-tag tl,qa    # everyone tagged tl or qa in the config
antler pr create --reviewer-tag all      # everyone tagged at all
antler pr create ... -d -            # description from stdin (easy to forget!)
antler pr edit 823 -d -              # fill in a description after the fact
antler pr edit 823 -t "new title" --reviewer-group dev-all
antler pr edit 823 --remove-reviewer <login>   # take one off; refused if they are not on it
antler pr edit 823 --ready           # publish a draft: mark it ready for review
antler pr edit 823 --draft           # and back again
antler pr watch 823 / antler pr unwatch 823
antler pr decline 823 / antler pr reopen 823

# Bitbucket: review-comment threads — a noun of its own, no bare form
antler comment resolve 823 681775    # settle a review thread (comment unresolve reopens)
antler comment edit 823 681775 -m "..." --blocker   # fix a comment you posted (Bitbucket)

# what changed since you last looked, then what has stalled (local state only, never touches the server)
antler log                         # my issues + my PRs + watched: changes, then what has stalled
antler log --seen                  # mark everything in scope as seen
antler log --stale 4               # lower the waiting threshold for one run
antler log watch PROJ-402 acme-web/810
antler log unwatch PROJ-402
antler log ping acme-web/864       # record that you chased it out of band
antler log unping acme-web/864

# Confluence
antler spaces                     # global spaces, every page of them up to -n (default 50)
antler spaces --type all -n 500   # personal ones too (--type personal for only those)
antler cql "hierarchy tree"
antler page 1002801536
antler page --title "acme-web build" --space ACME
antler page attachments 1002801536            # what is attached to the page
antler page attachment-get 1002801536 --all  # into $TMPDIR/antler-attachments-<uid>/page-1002801536/ (Confluence only)

# terminal UI (a human at a keyboard; see The terminal UI below)
antler tui
antler tui --fixtures DIR                  # canned JSON, no network and no VPN
antler tui --issue PROJ-355                # start on one issue; Esc goes back to the dashboard
antler tui --pr 823 --repo acme-web        # start on one pull request (--repo: default from config)

# field mappings (see Field mappings below)
antler fields export -o acme-fields.json   # this deployment's custom-field map, to a file
antler fields import acme-fields.json      # install it on another machine

# connecting antler to your servers (see Setting antler up below)
antler setup                               # a terminal-only wizard; refuses without a terminal
antler setup detect jira acme.atlassian.net   # which deployment answers there, asked anonymously
antler setup add acme --jira acme.atlassian.net --project ACME --dry-run   # a workspace profile, shown, nothing written

# organisation profiles and packs (see Packs below, and docs/configuration.md)
antler profile import acme.json            # install one profile under the name it declares
antler profile import examples/profiles/github.json   # or start from an example, then edit its placeholders
antler profile list                        # what is installed, and where
antler pack add <git-url> --ref v1.0.0     # install a pack of profiles and skills; asks first
antler pack add acme-pack-1.0.0.zip --sha256 <hex>   # or from a downloaded archive
antler pack list                           # installed packs, their origin, and whether a git one is behind
antler pack update                         # take each git pack's newer commit; asks per pack
antler pack remove acme-pack               # remove one, its organisations and plugins; asks first
```

Every one of these grouped forms has an older, flat, hyphenated name
(`pr-approve`, `issue-create`, `notif-watch`, `comment-resolve`, and 31 more)
that still resolves — a hidden alias kept for scripts, shell history and
`SKILL.md`/`AGENTS.md` copies installed before this change, but no longer shown
in `--help` or completion. Run under its old name, a command says so on stderr
before anything else (`` antler: `pr-diff` is now `antler pr diff` ``), and its stdout
is the grouped form's byte for byte. `antler issue attachment-get` is the one verb that kept
its hyphen even after moving under a noun; renaming it was judged a separate,
later decision.

Shared flags, valid **before or after** the subcommand: `--json`, `--json-raw`,
`--max-chars N`. The commands that read no server's document and print no
body -- `context`, `config`, `auth`, `profile`, `pack`, `setup`, `skill`,
`completion` and `mcp`, each with every verb under it -- leave `--json-raw`
and `--max-chars` out of their help, refuse `--json-raw` by name (exit 2),
and accept `--max-chars`, which changes nothing there, so `alias
antler='antler --max-chars 0'` works on every command. Shell completion
offers them neither, as their help does not, and their MCP tools take
neither `json_raw` nor `max_chars`. (Completion offers no flag a command
would refuse: once one of two flags it refuses together is typed -- `pr edit`'s
`--ready` and `--draft` -- the other is no longer offered.) `--max-chars` caps **each body** and marks the cut `... [+N chars]`;
`0` means no limit. `--json` is always complete and ignores it. `--json-raw` implies
`--json`, so it needs no second flag; what the two print apart is
[JSON output](#json-output), below.

`antler issues` lists a project rather than a person — `mine` is the worklist,
this is the project. It applies **no status filter**, so Done issues appear:
these lists are about what the project has been doing, and hiding work that
was just finished would make "recent" mean the opposite of itself. Narrow it
further with `antler issue query`.

With no `--project` and none configured, `antler issues` covers **every project
the organisation registers**: on Jira, its own default and the key on each of
its `projects` entries, as one `project in (A, B)`; on GitLab and GitHub, every
configured repository, one request each, merged newest first. `antler mine` does
the same on GitLab and GitHub. With nothing registered anywhere it still
refuses by name. `--project` names one, in the tracker's own terms: a Jira
project key, a GitLab project path (`group/project`) or a GitHub `owner/repo`.
On the code commands (`pr`, `repos`, `branches` and the rest) it is instead
the namespace a bare `--repo` is in: a Bitbucket project key, a GitHub owner
or a GitLab group.

`antler issue query` sends the **tracker's own query language**, exactly as
typed, and checks nothing: JQL on Jira, GLQL on GitLab (`POST /api/v4/glql`,
which needs GitLab 18.7, and a query that names a `project` or `group`), and
GitHub's issue search syntax on GitHub (`/search/issues`; add `is:issue`, or
pull requests come back too). A malformed query is answered by the server's
own error. `antler jql` is the old name and still works.

`--field <name or id>` (repeatable) fetches a custom field with every issue in
the same search, resolved as `antler issue --field` resolves it: a line under
each row in text, and `extra` keyed by field id on each issue under `--json`.
A name this instance has no field for is said once; on a tracker with no custom
fields every name is absent and nothing more is asked.

`--sort` takes `updated`, `priority`, `key`, `summary`, `assignee` or `status`.
Each carries the direction anyone actually wants — newest first, High first,
otherwise A–Z — so there is no separate direction flag. `key` sorts by issue
number, numerically.

On a GitHub tracker only `updated` and `created` are sent (newest first); the
other names are refused by name rather than ignored, as GitLab's are.

`--sprint` means the project's open sprint (`sprint in openSprints()`). Reading
the Sprint field off an issue would name every sprint it has ever been in,
including closed ones. It is Jira's question: a GitLab or GitHub tracker
refuses `--sprint` by name before any request — GitLab's nearest concept is an
iteration, GitHub's a milestone, and neither is a sprint — rather than
answering with the whole list.

## Setting antler up: `antler setup`

`antler setup` connects antler to a person's Jira, Confluence, GitHub, GitLab
or Bitbucket Data Center. It writes only what an ordinary hand setup would
have: one profile under `~/.config/antler/profiles/`, tokens in the vault
(`antler auth`'s own store), and `defaultOrganisation` in `config.json`. It
never writes `defaultProject` and never a shell file or Claude Code's
settings. A **workspace** is that profile: one organisation with its sources
and its project and repositories as the organisation's own defaults.

Two doors lead to the same engine:

- **A person runs `antler setup`** and answers questions (below).
- **An agent, or a script, uses the flag commands**: `setup detect`, `setup
  add`, `setup edit`, `setup remove` and `setup default`. There is no token
  flag and no environment variable for one, so the agent's part ends before
  the credential: the person types the token with `antler auth add <source>
  [--account <email>]`.

Bare `antler setup` is a read, but not an MCP tool, and not in
`antler __write-commands`: like `antler tui` it needs a terminal, and without
one it refuses (exit 1) before asking anything, naming the flag commands.

### The wizard

With no workspace installed it asks, one at a time:

1. which of Jira, Confluence, GitHub, GitLab (gitlab.com or your company's own)
   and Bitbucket you use. One code host per workspace; GitHub Enterprise
   Server and Bitbucket Cloud are named as not supported;
2. each address, as a host, a URL or a link copied from the browser
   (GitHub and gitlab.com are not asked). Antler asks the server, without
   signing in, which deployment answers. Jira found on Atlassian Cloud with
   Confluence beside it connects Confluence there too, or offers it; a server
   that cannot be told apart asks "Atlassian Cloud or your company's own
   server?"; one that answers as a web page (a sign-in portal, a VPN that is
   down) is said, and the address asked again, three times in all;
3. your account email, where the server's scheme wants one (Atlassian Cloud),
   and the token, with echo off. The token is used at once to sign in and
   say who you are, held only in memory until the preview's yes, and sent only
   to the host it was typed for. A refusal gets one sentence and another try;
4. the Jira project (a numbered list of the projects the account can see),
   the repositories (GitHub's from the account), and a name for the workspace.
   On GitHub and GitLab both roles read the repositories, so the question --
   and the preview, if Enter skips it -- says that without one `antler mine`
   and `antler pr list` have nothing to read. A name already used by an
   installed organisation, source or project, a pack's included, is asked
   again, never suffixed.

It ends with one preview of every file, key and token it will write, and one
`Write these? [y/N]`. Nothing is written before that yes. After it, a `Try:`
line names the first command worth running in what was written -- `antler
mine`, `antler pr list` or `antler spaces`, under `--for <name>` with `antler
setup default <name>` beside it when the workspace is not the default -- or,
for a code host with no repository, the `antler setup edit <name> --repo ...`
that gives it one. With a workspace
installed, bare `antler setup` opens a menu instead: add a workspace, start
from an example in `examples/profiles/` (its placeholders are shown as
hints, never as an answer Enter gives), import a profile file, edit, delete,
make default, and test sign-in. Delete asks separately whether to remove the
token from the vault. An example's placeholder site, `your-site.atlassian.net`,
is refused as an address everywhere setup takes one: it can be somebody
else's real site, so type your own.

Edit changes one thing at a time. Changing an address, Enter keeps the one
the workspace has, unless that is still an example's placeholder, and an
address left as it was is said to be unchanged. Edit reaches only a profile
setup can read back without loss: one
organisation, its sources, project and repositories, and no key setup does not
model. A profile with two organisations, a `projects` block, a key setup does
not hold, or one from a pack or `$ANTLER_PROFILE_PATH`, is refused by name
with the reason and `antler profile show <name>`, and left byte for byte. The
menu still tests, makes default and deletes those.

### `antler setup detect <product> [address]`

Asks a server, without signing in, which product and deployment answers at an
address: `jira`, `confluence`, `github`, `gitlab`, `bitbucket` or `jenkins`
(`actions` is accepted and answers `unsupported` without a request: GitHub
Actions reads with GitHub's token, so there is no address to ask). Jenkins is
recognised through `/whoAmI/api/json`, which answers anonymously. It sends
unauthenticated GETs and nothing else, and follows no redirect, so a sign-in
portal is never read as a product. Outcomes:

| Outcome | Meaning | Exit |
|---|---|---|
| `found` | the answers decide a deployment and its contract | 0 |
| `ask` | it is the product, but not whether Cloud or your own server | 0 |
| `absent` | the host answers, and that product is not there | 1 |
| `not-api` | a web page or a redirect to another host | 1 |
| `unsupported` | GitHub Enterprise Server or Bitbucket Cloud | 1 |
| `unreachable` | the host does not answer at all | 3 |

It is not an MCP tool, and the Claude Code write guard never approves it
outright: either would let an agent probe any host it names without a
prompt. `--json` prints one document: `product`, `host`, `outcome`,
`deployment`, `contract`, `why`, `confluenceOnSite` and `probes` (one object
per request sent, never a value from a response); `CHANGELOG.md` has the shape.

### `setup add`, `edit`, `remove`, `default`

```sh
antler setup add <name> [--jira ADDR] [--confluence ADDR] [--github]
                 [--gitlab ADDR] [--bitbucket ADDR] [--jenkins ADDR] [--actions]
                 [--project KEY] [--repo REPO]... [--jenkins-folder NAME]...
                 [--deployment cloud|dc] [--default]
                 [--yes] [--dry-run]
antler setup edit <name> [the same, plus --no-project and --drop PRODUCT]
antler setup remove <name> [--default OTHER | --no-default]
antler setup default <name>
```

`add` creates the workspace. Detection decides each Atlassian address's
deployment; `--deployment` says it instead, and detection that cannot tell, or
finds no such product there, refuses rather than guesses. A `--dry-run`
without a terminal asks no server -- the write guard approves a dry run, and
the write queue previews with one, so a probe there would reach a host
nobody was asked about -- and its summary shows the deployment as `detected
when written`; `--deployment` decides it in the dry run too. `edit` changes an
address, adds or drops a product, or sets the project, repositories or Jenkins
folders (`--repo` and `--jenkins-folder` replace the list, and `''` empties it).
`--jenkins` and `--actions` connect the workspace's `ci` role (`--actions` only
beside GitHub, reading with its token); `--drop jenkins` or `--drop actions`
disconnects it. A workspace runs its builds on one of them, so switching is
refused until the current one is dropped, and `jenkins.repos` is never asked:
setup carries whatever the profile holds. `remove` deletes the profile; the
default workspace is refused without `--default <other>` or `--no-default`,
and a token is never removed with it (the output names `antler auth remove`).
`default` sets `defaultOrganisation` to an installed organisation.

Each prints every file and key it will write, then asks at a terminal, refuses
without one unless `--yes`, and writes nothing under `--dry-run` -- which still
prints the steps the write would end with (the `antler auth add` line among
them), each marked `[dry-run] after the write:`. They are
`scopeConfig` writes, like `pack add`: they touch this machine only, are named
in `antler __write-commands` with scope `config`, and an agent's go through the
write guard's prompt or queue. The first workspace becomes the default;
otherwise `--default` or `setup default` says so. An existing profile of the
same name is refused naming the file, and a credential key the vault already
holds for another host is refused by name rather than rebound. A GitHub or
GitLab workspace added with no `--repo` is said to leave `antler mine` and
`antler pr list` nothing to read, with the `setup edit ... --repo` that fixes
it, and a workspace that is not the default ends with `next: antler --for
<name> ...`, or the `antler setup default <name>` that makes it the one.
`antler mine`, `antler issues` and `antler pr list` with no repository say
the same command (`add one with:`), or the `antler config set` that adds one
for an organisation setup cannot edit.

What is never done: a token is not asked for, put on a command line, or sent
to any host it was not stored for; none is asked for, stored for or sent to an
example's placeholder host (`your-site.atlassian.net`, `example.com` and the
names under it) -- `auth add`, `auth setup`, the wizard and every read name
`antler setup edit <name> --<product> <your site>` instead, and so does the
next step `setup add` or `setup edit` prints; `defaultProject` is never written; and a
`defaultProject` that is already set is said, because it selects before
`defaultOrganisation` and so overrides a new default.

## Continuous integration: `antler ci`

Five reads and three writes: `ci rebuild`, `ci run` and `ci abort` (below) are
the only things it changes, and replay, and enabling or disabling a job, are
not offered. It needs an organisation with a `ci` role (see
[the `jenkins` section](configuration.md#the-ci-role-and-the-jenkins-section)),
filled by a Jenkins server or by GitHub Actions
([`ci` on GitHub](configuration.md#ci-on-github)). The text below is Jenkins'
unless it says otherwise; [GitHub Actions](#ci-on-github-actions) says what
differs.

```sh
antler ci jobs [<folder-or-project>] [--all] [--disabled]   # jobs, disabled ones too, last result; --disabled adds orphaned branch jobs
antler ci builds <path>                                     # recent builds of one job
antler ci builds --pr 854 --repo repo-one                   # also --branch, --commit <sha>, --key KEY-123
antler ci build team-folder/repo-one.pullrequests/PR-854#3  # result, stages, failing step's log tail, failing tests
antler ci log <path>[#n] [--step <id> | --stage <name> | --full] [--tail n]
antler ci params <path>                                     # the parameters a job defines: type, default, choices, description
```

A job is its path below the server root, `/` between levels; a branch is typed
as git spells it (`feature/KEY-123-x`) and encoded for you. A path without a
folder is resolved like this: if its first segment is one of the configured
`jenkins.folders` it is taken from the root; otherwise it is looked up inside
those folders, and used when exactly one job matches (more than one is refused,
listing them). A build is `<path>#<n>`, or the path alone for its last build.
Searches (`--pr`, `--branch`, `--commit`, `--key`) cover `--repo`, or the
remembered repos that have a `jenkins.repos` entry, never the whole folder.
`ci jobs` shows disabled jobs by default; `--disabled` adds the *orphaned* branch
jobs (a branch that no longer exists). `--limit` on a search bounds the builds read
per job, and a `--commit` or `--key` search reads each project in one request.
`ci build` shows the failing step's last 40 lines and at most 20 failing tests;
`ci log` defaults to the last 200 lines. On Jenkins a tail is the END of the
log: `consoleText`, which Jenkins streams, is read to its end with only a window
of its last lines kept, so a huge log's tail is its real last lines, not the end
of its first 64 MiB, and nothing makes the server hold the log in memory to
answer. A tailed `ci log` is not capped by
`--max-chars`; `--full` (the whole console) is, and the cap keeps the end of the log.
`--full` reads at most the first 64 MiB of a console (or of each GitHub job's log),
and when that is where it stopped it says so rather than ending as if the log did:
a last line `[... the log continues past the 64 MiB antler reads of it, so this is
not all of it]`, a note on stderr, and `"truncated": true` in `--json`.
A login page answering for the log is refused (`answered with HTML ... Is the VPN
up?`, or on GitHub `... Check your network connection, or the host's status
page.`), as it is for every JSON read, rather than printed as the log.
A log is read for as long as it keeps arriving -- a long console on a slow
link is not cut off at 30 seconds -- and fails with `the transfer stalled`
only when the server sends nothing for 30 seconds. Every command takes `--json`; the MCP
server exposes them as `antler_ci_jobs`, `antler_ci_builds`, `antler_ci_build`,
`antler_ci_log` and `antler_ci_params`. Result and running state are separate: a running build is
never reported as its previous result.

`ci params` reads the job's parameter definitions
(`api/json?tree=property[parameterDefinitions[...]]`) and lists each one's
name, type (`string`, `text`, `boolean`, `choice`, or `unsupported` with its
Jenkins class), default (quoted; `no default` when Jenkins names none) and, for
a choice, its choices; a description follows on its own line, folded to one
line and cut at 200 characters. An `unsupported` parameter -- a password, a
file, a run, credentials, a plugin's type -- is shown without its default,
which may be a secret, and is the one `ci run` refuses the job for. It takes a
job path, not a build. `--json` prints `{"job": [...], "parameters": [{"name",
"kind", "class", "default", "choices"?, "description"?}]}`: `default` is
`null`, never absent, when there is none (always for `unsupported`), and
`choices` appears for a choice only; `--json-raw` prints the same document.

### Rebuilding, starting and stopping a build

```sh
antler ci rebuild <path>[#n] [--dry-run] [--yes]   # WRITE: queue a new build with build n's exact parameters
antler ci run <path> [--param NAME=VALUE]... [--from n] [--dry-run] [--yes]
                                                   # WRITE: queue a build with chosen parameters
antler ci abort <path>[#n] [--dry-run] [--yes]     # WRITE: stop a running build
```

All three are ordinary writes (see [Writes](#writes)): they print what they are
about to do and ask, refuse without a terminal unless `--yes`, and `--dry-run`
prints the exact request and sends nothing. A build is addressed as the reads
address one; the path alone means its last build.

`ci rebuild` reads the parameters build `n` ran with
(`<n>/api/json?tree=actions[parameters[_class,name,value]]`) and sends them
back unchanged: a bodiless `POST <job>/build` when it had none, a form-encoded
`POST <job>/buildWithParameters` when it had some. The confirmation lists each
one. A parameter whose value Jenkins does not return as it ran -- a password,
a file, credentials, a run parameter, or any type antler does not know to
round-trip as a plain value -- refuses the whole rebuild before the prompt,
naming the parameter and its type; a default is never substituted. String,
text and boolean parameters round-trip. Jenkins answers with `201` and the
queue item in `Location`, which is printed (`queue item: ...`); the build
number is not known until an executor takes it. A parameter the job has gained
since build `n` takes the job's default, as it would in Jenkins' own UI.

`ci run` starts a job with parameters you choose, which a rebuild cannot: a
deploy job whose last build ran an old version is run with `--param
VERSION=<new>`. It reads the job and its parameter definitions (as `ci params`
does) and resolves **every** parameter the job defines: a `--param` value,
else -- with `--from <n>` -- the value build `n` ran with (read as `ci rebuild`
reads it), else the job's default. The confirmation lists every one of them,
not only the ones set, each marked `(set)`, `(default)`, `(from #n)`, or
`(default; #n did not have it)`, with `, empty` added for an empty value; a
value longer than 120 characters is cut there, and `--dry-run` prints the
whole form. Every value is sent, defaults included, so what runs is what was
shown rather than whatever Jenkins fills in: a form-encoded `POST
<job>/buildWithParameters`, or a bodiless `POST <job>/build` for a job that
defines no parameters.

Refused before the prompt, each by name with the reason, all at once: a
`--param` without `=` or with an empty name, a name given twice, a name the job
does not define (the refusal lists the names it does), a boolean that is not
`true` or `false`, a choice not among the choices (listed), a parameter
nobody set whose default Jenkins does not name or that is not itself a valid
value (a choice default no longer offered), and any parameter of a type
other than string, text, boolean and choice -- which refuses the whole run,
naming each one and its class, even when it was given a value. With `--from`
also: a parameter build `n` ran with that the job no longer defines, and a
value of `n`'s that cannot be carried over (an unsendable type, a boolean that
is not `true`/`false`, a choice no longer offered) unless `--param` sets it.
`--from` takes a build number, 1 or more; a path ending in `#n` is refused
with a pointer to `--from n`, so a run never starts from a build's values
because of a habit. A folder, a multibranch project, an organisation folder or
any job but a pipeline or a freestyle one is refused (a `POST` to its `build`
is a scan, not a build), and so is a disabled job.

`ci abort` reads the build first and refuses one that is not running ("build
#n of <job> is not running; it finished <result>"), before any prompt. The
confirmation names the job, the number, its cause and how long it has been
running; then `POST <job>/<n>/stop`. Jenkins stops the build at the next point
it can interrupt, after it has answered, so the result says the stop was
requested.

Neither fetches a CSRF crumb: an API token is exempt from them. A `403` whose
page names a crumb is reported in Jenkins' own words, and nothing is retried.
A reply that is not Jenkins' answer to the write -- a redirect off the server,
an HTML page where `201` was expected -- is reported as an outcome to check,
not as success. None of the three is an MCP read tool; each is a queued write
tool (`ci_rebuild`, `ci_run`, `ci_abort`), whose `param` is an array of
`NAME=VALUE` strings. Where the server named no queue item (a Jenkins reply
with no `Location`, a GitHub dispatch), the result says so and names `antler ci
builds <path>`, which lists the build once it starts.

`--json`: `ci rebuild` prints `{"job": [...], "rebuiltFrom": n, "parameters":
[{"name", "value", "class"}], "queueUrl"}`; `ci run` prints `{"job": [...],
"from": n, "parameters": [{"name", "value", "class", "source",
"notInBuild"?}], "queueUrl"}`, where `from` is absent without `--from`,
`source` is `set`, `default` or `from`, `class` is the definition's, and
`notInBuild` is `true` on a default build `n` did not have; `ci abort` prints
`{"job": [...], "number": n, "stopRequested": true}`. `--json-raw` prints the
server's reply body, which for all three is empty, so it prints nothing.

### `ci` on GitHub Actions

Everything above is addressed by the same words; what changes is what a job, a
build and each write mean. Every read and write below was measured against
github.com in December 2026.

- **Addressing.** A job path is `owner/repo/<workflow file>` for a workflow
  (`acme/widgets/ci.yml`; a workflow outside `.github/workflows/` is its
  numeric id -- one of GitHub's own, such as Dependabot's, listed with a path
  like `dynamic/dependabot/update-graph`, which `ci jobs` shows as not
  buildable and `ci params` and `ci run` refuse by name, since it has no file
  and no `workflow_dispatch`), and `owner/repo/<workflow>/<branch>` for that workflow's runs on
  one branch (`acme/widgets/ci.yml/feature/x`; the branch may hold `/`).
  `antler ci jobs owner/repo` lists a repository's workflows; the bare `ci jobs`
  lists those of every `github.repos` entry, and an owner alone, or the root,
  is refused (GitHub has no job root). A path of two or more segments that
  starts with no `github.repos` entry is looked up under each entry and, found
  under none, walked from the root as a repository you named in full: any
  `owner/repo` you type is read, and the list only bounds a sweep that names no
  repository and resolves a bare name. One segment that no entry holds is `no
  such job`. A branch view holds that branch's own runs: a pull request's run,
  and a fork's same-named branch, are not in it. `ci jobs` shows each
  workflow's newest run from one more request -- the repository's newest 100
  runs, of every workflow -- so a workflow with no run among them shows `-`.
- **A build is a workflow run, and its number is the run id**, not the
  per-workflow `#57` GitHub's page shows, because every endpoint takes the id.
  `ci builds` prints the number to type next: `antler ci build
  acme/widgets/ci.yml#<run id>`. A run of another workflow is refused, not
  shown under the wrong heading. A build is the run's latest attempt, and its
  stages are its jobs (`ci log --stage <job name>` reads one job's log). A
  run id is eleven digits, so the `#` column is wider than Jenkins'.
- **The job column is the workflow**, never the branch or the pull request: a
  build's job is always `owner/repo/<workflow>`, and the branch is in `--json`.
  A four-segment `owner/repo/workflow/branch` is a path you type, never a
  build's job.
- **`ci builds --pr` and `--branch`** read the repository's own run listing:
  every workflow is its own job, a pull request's build is the worst of each
  workflow's newest run of its head commit, and a pull request from a fork is matched
  by its head repository and branch (GitHub gives a fork's run no `pull_requests`).
  `--repo` takes `owner/name`, or a bare name that appears once in
  `github.repos`. A pull request whose fork was deleted prints `build:
  unavailable (the pull request's fork was deleted ...)` -- GitHub names no head
  repository its runs could be matched to -- and a `--pr` sweep over several
  repositories skips it. `antler pr`'s `build:` line and the TUI's CI tab and
  Overview read the same way.
- **`ci rebuild` re-runs the run**: every job, as its next attempt, on the same
  commit, ref and event payload (`POST .../runs/{id}/rerun`; failed-only is a
  different action and is not offered). It sends no parameters, and the
  confirmation says "antler sends no parameters" instead of claiming the run had
  none. A run that has not finished, or was created more than 30 days ago
  (GitHub's limit), is refused before the prompt. `--json`'s `parameters` is
  `[]` and `queueUrl` is the run's page.
- **`ci run` dispatches a workflow on a branch** (`workflow_dispatch`), so the
  path must be the four-segment one; the workflow must be active and its file
  at that branch (read as `refs/heads/<branch>`) must have a
  `workflow_dispatch` trigger. `ci params` reads the same file's inputs --
  `string`, `boolean` and `choice` are supported, `number` and `environment`
  are `unsupported` and refuse the run, and a workflow using YAML anchors,
  aliases, merge keys or tags is refused rather than half-read. Every input is
  sent as a string, defaults included, so the confirmation is what runs. `--from`
  is refused: GitHub does not report the inputs a run was dispatched with.
  GitHub answers `204` with no run (measured), so `queueUrl` is `""` and the
  output names `antler ci builds`. The dispatch sends `"ref":
  "refs/heads/<branch>"`, and the run starts on that ref with each input exactly
  as shown (measured with a branch holding `/` and an input holding spaces,
  quotes and non-ASCII). The confirmation links the workflow's file at that
  branch.
- **`ci abort` is a plain cancel** (`POST .../runs/{id}/cancel`); force-cancel,
  which skips `always()` steps, is not offered. GitHub answers `202` and the
  run ends `aborted` (measured). A run that has finished is refused before
  anything is sent, and one that finishes in between is reported as no longer
  cancellable. Its confirmation says when the run started, never how long it
  has run, so the plugin's queue, which sends a write only if its dry run made
  again reads the same, can send it.
- **The failing step is a step of a job, `<job id>:<step number>`.** GitHub
  keeps a log per job, not per step, so `ci build`'s tail and `ci log`'s default
  for a failed run cut the failing step's part out of its job's log: from the
  step's `##[group]Run` line to the next. When the `Run` lines and the steps
  that ran do not pair up one to one (a composite action prints one per inner
  step), nothing is guessed: the job's log is cut after its last `##[error]`
  line, so the post-job cleanup cannot push the error out of the tail.
  `--step` takes either form; a job id alone is the whole job's log, as
  `--stage <job name>` is. A job still running shows the time since it started.
- **`ci log` reads the run first**, then its jobs' logs, each under a `=== job
  ===` header, newest job first for a tail. GitHub answers a log with a redirect
  to another host; antler follows it with no credential attached. A run's job
  or a repository's workflow listing past 10 pages of 100 is refused, never
  shown in part; a run listing stops at 5 pages (a search for a branch's
  last run says "among the newest N runs"), and a branch list past 10 pages is
  refused.
- **No test results.** GitHub keeps none this role can read, so `ci build`
  shows no failing-tests section.
- **`--json-raw`** is GitHub's own first page of the workflow listing for `ci
  jobs` and of the run listing for `ci builds`, and the run itself for `ci
  build` and `ci log`, as the code role's listings keep their first page.
- **A write takes the full path when the repository set `github.repos`.** If
  the repository's own `.antler/project.json` or marker carries `github.repos`,
  a short path (`ci.yml/main`) is refused for a write -- type
  `owner/repo/workflow/branch` -- though reads still use those entries.

## Boards: `antler board`

Reads only; no card is moved, ranked or assigned from here. Jira Data Center
only (the Software application's agile API): another tracker, or a Jira whose
deployment has not been measured, is refused by name.

```sh
antler board list [--project KEY] [--mine] [--limit N]    # a project's boards: id, type, project, name
antler board show <board> [--mine] [--quick-filter NAME|ID] [--limit N]   # columns with their cards
```

`board list --mine` ranks the boards that hold an open issue assigned to you
(a status not in the Done category), newest activity first, ties to the lower
board id. It asks one request per board, for only the newest of your open
issues, and checks at most the first 10 boards (it says so when it stopped
there). A board counts as the project's when the server locates it in that
project; a server that locates none of its boards has them all counted, and
Data Center locates none (measured): every board its listing names for the
project is asked.

`board show` reads the board's columns, then its cards: a scrum board's are the
active sprint's, and a kanban board's are read with the board's own sub-query.
With several sprints active (measured: a sprint weeks past its end can stay
active beside the current one), antler's decision is to show the one whose
start-to-end range holds now, else the one ending first (ties to the lower
id), and to count the rest. A scrum board with no active sprint says so and
reads no cards: the backlog is not shown. By a second decision, every card
read, scrum or kanban, also asks for
`statusCategory != Done OR updated >= -14d`, as Jira's kanban "hide completed
issues older than 2 weeks" does, and the count is of what the board then
shows. A board's own sub-query cannot be relied on for that (measured):
Jira's default for a new kanban board only hides issues in released versions.
A card goes in the column holding its status id, never its name; one no
column holds is counted as `+n not on a column`. `--mine` and
`--quick-filter` are ANDed into the read, and an unknown quick filter is
refused by name, listing the board's. Jira Data Center serves no quick
filters: its agile API has no quick-filter endpoint (measured: it answers
404), so there `--quick-filter` is refused by name before any request. Story
points are the custom field named `Story Points`, resolved like any custom
field (`jira.fields.story_points` overrides it); where it does not resolve the
cards carry no points, and the read does not fail. Both commands take `--json`; the
MCP server exposes them as `antler_board_list` and `antler_board_show`.
`board list --json-raw` is the server's page; `board list --mine` and
`board show` have no one server document (they are assembled from several
responses), so `--json-raw` is refused there.

## The three verbs

```
antler status          where things stand
antler log             what changed since you last looked
antler show <ref>      one entity of any kind
```

**`status` and `log` answer different questions.** `status` is your working
state: open issues by status, your pull requests and whose move each is, reviews
waiting on you, anything watched. `log` is the change list — what has moved
since the last time you looked, which is the report you clear.

`status` **never marks anything seen** — it is a list of lists, and a list says
a thing moved while opening it says you read it. `log --seen` is the one that
marks, and it still refuses through a pipe unless you asked for it.

A section `status` tried to read and could not (a 401, a host that did not
answer, an SSO page where the API should be) is **reported, not left out**: the
text report says `could not be read:` under its heading, `--json` gives it
`"rows": []` and an `"error"` string, the rest of the report still prints, and
the exit code is non-zero (1, or 3 for an unreachable host) -- as with
`--all-orgs` when one organisation fails. A failed code read is one section,
`pull requests and reviews`, since the three code sections come off one fetch.
A role the organisation does not fill is still left out without a word and
leaves the exit code alone. An organisation that fills neither `issues` nor
`code` gets one line saying so, with `antler context` and `antler setup` as
the next steps, and exit 0; nothing resolved at all (no profile, or several
and none selected) is an error, exit 1, with the message `antler context`
gives.

`status --waiting` adds who each pull request waits on and how long it has been
quiet, by the same rule `log` uses. It adds a section, "reviewed, waiting on
them": pull requests you review and have already approved or marked
needs-work. In `--json`, every pull-request row in the three code sections
gains a `waiting` object; issue and watched rows do not:

```json
"waiting": {"on": "them", "who": "<author>", "since": "2023-11-14T22:13:25.000Z",
            "quietMs": 93600000, "pinged": "2023-11-14T22:13:25.000Z", "staleAfterMs": 172800000}
```

- `on` is `me` or `them`, the value `log --json` calls `ball`; `who` is the
  person or group named for it.
- `since` (ISO 8601, like every time in `--json`) is when it went quiet: the newest activity (on `me`: the newest
  activity that is not yours), or the pull request's `updated` when that is
  later, the host has no activity feed, or the fetch fails. A ping moves it
  only when it is waiting on them.
- `quietMs` is now minus `since`, in milliseconds. `pinged` is your last ping,
  absent when there is none. `staleAfterMs` is the `notif.staleHours` threshold for that
  side.

Every pull request gets the object, moved or not and under the threshold or
not. For the same `-n`, `log --json`'s `waiting` list covers the same pull
requests, plus watched ones, that are past `staleAfterMs` and have not moved
since you last looked. The text report adds `· quiet <dur>` to each
pull-request row in the code sections. It costs one activity request per pull
request, which is why it is opt-in.

The "watched" section names each pinned entity the way you'd read it — `PR
#823 · PROJ/acme-web`, `MR !42 · group/sub/project`, or an issue by its key —
rather than printing the raw ref it is stored under. It also never repeats a
row a section above it already showed: a watched pull request that is also in
"my open pull requests" or "reviews waiting on me" appears once, up there.

`show` dispatches on a ref and prints what the named command prints. It adds no
formatting of its own, so `antler show acme-code:PROJ/web#823` is
`antler pr 823 --repo PROJ/web` down to the byte. Bare forms work too: a
ticket key, and `<repo>/<pr-id>`, which is `antler pr <pr-id> --repo <repo>`.

## Entity refs

Everything `antler` marks, watches or pings is named by a **ref**, and a ref says
which source it came from:

```
acme-jira:ACME-355                      an issue
public-github:#42                       a GitLab or GitHub issue, named by its number
acme-bitbucket:PROJ/acme-web#823        a pull request
widget-gitlab:group/sub/project!42      a merge request
acme-confluence:SPACE/123456            a page
```

`<source>:#<n>` is always an issue: a pull request ref carries its
repository, so nothing before the `#` can only mean an issue number on that
source's tracker. `<source>:!<n>` is refused -- a merge request has no
single-repository shorthand.

The part before the colon is the **source name** — what `antler context` prints —
not the kind. A kind cannot say which server answered, and an organisation with
two Jiras would have two tickets wearing one name.

`#` and `!` are what make the path unambiguous: neither can appear in a repo or
project path, so the path is everything before the sigil however many `/` it
holds. Both parse from any source, so a ref pasted out of a GitLab URL works;
which one is printed follows the source's own vendor.

You rarely type one. The bare forms still work everywhere they did — a ticket
key resolves against your organisation's issues role, a bare number against its
code role — and `antler` prints refs so you have something unambiguous to paste
back.

`~/.local/state/antler/seen.json` holds these refs. A file written before refs
existed is migrated the first time a command reads it; the change reaches disk
on the next write, so a read alone leaves the file untouched. A pre-ref key
is migrated to the **primary** organisation's sources, even on a run that
`--for` narrowed to another, because that is the organisation it was written
under.

## A project binding several organisations

A [project config](configuration.md#a-project-binding-several-organisations)
can bind further organisations under `also`. The **primary** answers every
unqualified command and takes every write; the others are read only when a
ref or `--for` names them, or `--all-orgs` reads across. With one
organisation -- every setup without `also` -- none of what follows changes
any output.

### `--for` narrows within the project

`antler --for <organisation> ...` inside a project that binds that
organisation **narrows** the run: the same project, settings and marker, with
that organisation acting. `antler context` says so on its `because` line:

```
  organisation  public
  bound         inhouse (primary), public
  because       --for flag, within project "mainline" (roots match)
```

Nothing else narrows. `$ANTLER_PROJECT` keeps its meaning -- it is set once
per shell, and narrowing would make one export mean a different
organisation in every directory -- and a `.antler.json` naming `org:<x>`
places the clone rather than narrowing. `--for` naming a project, or an
organisation the project does not bind, leaves the project, as it always
has. A narrowed run cannot be saved as a marker:

```
a marker places a clone in a project or an organisation; it cannot save --for narrowing to "public" within project "mainline" -- run it without --for to pin the project
```

### A key names one organisation

Every argument that takes a key also takes a [ref](#entity-refs), and each
command declares which role its key belongs to:

| Role | Commands | Narrowed by |
|---|---|---|
| issues | `issue`, `issue comments`, `issue attachments`, `issue attachment-get`, `issue history`, `issue assign`, `issue attach`, `issue comment`, `issue edit`, `issue transition` (and `move`), `issue vote`, `issue unvote`, `issue watch`, `issue unwatch`, and both keys of `issue link` | -- |
| code | `pr`, `pr activity`, `pr approve`, `pr checks`, `pr comment`, `pr comments`, `pr commits`, `pr decline`, `pr diff`, `pr edit`, `pr merge`, `pr needs-work`, `pr reopen`, `pr unapprove`, `pr watch`, `pr unwatch`, `comment edit`, `comment resolve`, `comment unresolve` | `--repo` |
| wiki | `page`, `page attachments`, `page attachment-get` | `--space` (`page`) |
| the ref's own kind | `show` | -- |
| issues or code, per argument | `log watch`, `log unwatch`, `log ping`, `log unping` | -- |

The retired flat names (`pr-approve`, `move`, ...) are built from the same
declarations. Every other command takes no key and acts on the organisation
that acts.

**A ref goes to the bound organisation that uses its source in that role**,
primary first, and nowhere else. A ref naming a source no bound organisation
uses is refused, in every setup, one organisation included -- it used to be
read from the acting source whatever its prefix said:

```
source "other-jira" fills no issues role for project "mainline"; a ref names a source of inhouse, public
```

A ref the grammar refuses is refused by name (`"nope:#4x" has nothing on one
side of its #`) rather than handed to the primary as a bare key. With
`--repo` or `--space` and a ref naming another path: `--repo <x> and the
ref's <y> disagree`. `log unwatch` and `log unping` take a ref as written,
bound or not: removing a mark reaches no server, and a watch on a source no
longer bound could otherwise never be removed.

**A bare key never reaches a non-primary organisation.** Each bound
organisation's source either claims the key or does not, decided from the
key's shape and configuration alone, never from a request -- a refusal reads
no credential:

- a Jira claims a `PROJ-123` key, and only its own projects' when
  `jira.issueKeyPrefixes` (or else `jira.project`) is set;
- a GitLab or GitHub tracker claims `42`, `#42` and `<path>#42` -- the last
  only on the one tracker listing `<path>` among its repos, when one does;
- a code host claims a number, narrowed by `--repo` to the one listing it --
  or, with no `--repo`, by the checkout's `origin`, as a single organisation
  already places one: `antler pr 5` in the primary's own clone is the
  primary's, and in a clone only another organisation lists it is refused
  naming that organisation's ref;
- a Confluence claims a page id; a GitLab wiki claims a slug only with
  `--space` naming one of its repos.

When nothing claims the key, or only the primary does, it goes to the
primary, and whatever the primary says about it reads as before. When two
claim it, or only another organisation does, it is refused, listing every
ref it could mean:

```
"42" could be an issue on more than one of this project's trackers; name one:
  inhouse-gitlab:#42       (organisation inhouse, primary)
  public-github:#42        (organisation public)
  or narrow the run with --for <organisation>
```

and, with a primary `acme` whose tracker is a Jira, which never claims `#42`:

```
"#42" is not an issue the primary organisation acme's tracker claims, and a bare key never reaches another organisation; name it:
  public-github:#42        (organisation public)
  or narrow the run with --for <organisation>
```

Every candidate is runnable as printed. These examples have one repository
per tracker; a GitLab or GitHub tracker listing several prints one ref per
repository (`public-github:public/antler#42`, `public-github:public/site#42`),
because `#42` alone names none of them.

A pull request id or a page id is refused the same way, naming a code host
or a wiki where these name a tracker.

Two bound organisations sharing one source are one candidate, under the
first of them.

### `issue link` across two sources is refused

No tracker stores a link to another server's issue, so a link whose two keys
route to two organisations is refused before any request is sent:

```
issue link joins two issues on one tracker: inhouse-gitlab:#1 is organisation inhouse's, public-github:#2 is public's; no tracker stores a link to another server's issue -- mention it in a comment instead
```

Two refs naming one source, or two bare keys routing to one organisation,
link as before. `issue link --types` lists the acting organisation's types.

### A key in a flag is routed too, and never moves the command

`issue create --parent` and `--related-to`, `issue link --remove`, and
`antler tui --issue`/`--pr` take keys as well. Each takes a `<source>:<key>`
ref, and each goes through the same step a positional key does. A ref naming
the source the command acts on is that source's key. A bare key two trackers
could hold is refused naming both refs. A key of another organisation is
refused rather than followed, since a flag never decides where a write goes:

```
--parent public-github:#42 is organisation public's, and this command acts on organisation inhouse; a key given in a flag never moves the command -- run it with --for public
```

With one organisation a bare key is passed on exactly as typed.

### A write to another organisation says where it goes

A write the primary would not take -- routed by a ref, or under `--for` --
prints a `target:` line straight after its summary, before it asks, in the
`--dry-run` and `--yes` paths alike:

```
  target: organisation public (source public-github at api.github.public.example), not project mainline's primary inhouse
```

A write to the primary prints no such line, so every existing prompt and
`--dry-run` is byte-identical. An agent passing `--yes` leaves the line in
its transcript for the person to read.

### Reading across: `--all-orgs`

`issues`, `mine`, `pr list` and `log` take `--all-orgs`, which runs the
command once per bound organisation -- sequentially, primary first, never
concurrently, so it adds no burst a host's budget does not already pace.
`-n` applies per organisation. Nothing else fans out: `issue query` and
`cql` are one query in one tracker's language, `repos`, `spaces`,
`branches`, `reviewers`, `users` and `issue fields` describe one source
(`--for` reaches another), `whoami` is the acting organisation's, and
`status` is not included.

- **Text:** each organisation's block starts with `── <organisation>
  (primary) ──` or `── <organisation> ──`, then that organisation's own
  output. Every identifier column prints the ref rather than the bare key,
  because a bare key copied out of a fan-out may be the ambiguous one.
- **`--json`:** one document,
  `{"organisations": [{"organisation", "primary", "result"} | {"organisation", "primary", "error"} | {"organisation", "primary", "skipped"}]}`.
  `result` is the organisation's own document -- what the command emits for
  it alone, re-indented -- so a consumer reuses its parser; rows inside it
  keep their bare keys, and the group names the organisation.
- **A skipped organisation** is not a failure. One filling none of the
  roles the command reads (a tracker-only organisation under `pr list`;
  `log` needs both a tracker and a code host) prints its heading and
  `(fills no code role)`; one that would send an earlier block's read again
  prints `(source <s> read under <organisation>)`, so those rows are listed
  once. That is the same source asked the same thing: for `mine`, and for
  `log`'s own issues, any organisation on that tracker; for `issues`,
  `pr list` and `log`'s pull requests, only one whose project and
  repositories there are the earlier block's too -- two organisations on one
  Jira with their own projects are each read. Under `--json` the group
  carries `skipped` with that reason and neither `result` nor `error`. The
  exit code is unaffected.
- **`--json-raw`** is refused (`--json-raw has no one server's payload under
  --all-orgs; use --json`).
- **A failing organisation** does not stop the others. In text its block
  says `antler: <organisation>: <error>` on stderr and the next block
  follows; under `--json` it is an `error` group. An `also` organisation
  that is not installed, or does not resolve, is its own failed block with
  that reason. **The exit code** is non-zero when any organisation failed,
  and 3 when any of them was unreachable -- not necessarily the first.
- **Under a `--for` that narrowed the run to another organisation** it is
  refused: `--for narrowed this run to "public"; --all-orgs reads every bound
  organisation -- pass one`. `--for` naming the primary is allowed, since
  that is where the fan-out starts anyway.
- **A flag naming something on one server is refused** with it: `--repo`
  and `--project` on all four, `--assignee` on `issues` and `--reviewer` on
  `pr list`. The value would be sent to every bound organisation's host, so
  one organisation's repository, project or login would reach another's.
  Scope such a run to one organisation with `--for <organisation>` instead.
- **`log --all-orgs`:** each block reads only the watched refs its own
  organisation's sources hold, so no watched entity appears twice, and its
  summary counts that block's watches (`--json`'s `watching` is that
  block's list). `--seen` marks each block's rows, and pings are pruned per
  block. A watched ref whose source no bound organisation uses is reported
  once, as `antler: skipping watched <ref> (source <s> is not bound here)`.

A plain `antler log`, without `--all-orgs`, still reads a watched ref from
the organisation owning its source. Such a row prints its ref before its
title, and with several organisations bound the `chase one with:` line
prints the row's ref rather than `<repo>/<id>`, which every bound code host
could claim.

The shape does not vary with the configuration: `--all-orgs` with one bound
organisation uses the fan-out shape too.

## JSON output

For the commands that read a **code host**, a **Jira** or a **wiki**, `--json`
prints a **normalised model**: one shape for a pull request, a branch, a diff or
a comment; one for an issue, a comment, a field screen or a transition; and one
for a page or a space — whichever server answered. `--json-raw` prints what those
same commands printed before the model existed.

The code-host seven are `pr`, `pr list`, `pr diff`, `pr comments`, `branches`,
`repos`, `reviewers`. The Jira ones are `issue`, `issue comments`,
`issue attachments`, `issue query`, `issues`, `mine`, `issue fields`,
`issue transition` with no target, and `issue link --types`. The wiki ones are
`page`, `cql` and `spaces`. `pr commits` and `issue history` came later and
emit the model too.

| Command | `--json` |
|---|---|
| `pr <id>` | the pull request, plus a `merge` object holding the mergeability check — a second request, so it is absent under `--no-merge-check` and has no `--json-raw` counterpart; with a `ci` role and a repository the ci source joins (a `jenkins.repos` entry on Jenkins; any GitHub repository on GitHub Actions) it also carries `build` (and `mergeBuild` for a merged PR) and prints a `build:` line, `stale` when the head has not been built, `unavailable (<reason>)` when the CI server cannot be asked. It also carries `checks`, the `pr checks` array below, and prints a `checks:` summary line — absent under `--no-checks`, and absent when the checks could not be read, with `checksUnavailable` holding the reason; the pull request's own read never fails for them |
| `pr checks <id>` | `{"id", "commit", "checks": [{"key", "name", "kind", "state", "rawState", "url", "description", "updated", "commit"}]}`. `commit` is the head sha. `checks` is always an array: `[]` is the server reporting nothing, and a failed read is an error, never `[]`. `state` is `success`, `failure`, `running`, `pending`, `cancelled`, `skipped` or `unknown`; `rawState` the host's word. `kind` (GitHub only: `status` or `check-run`), `url`, `description`, `updated` and the check's own `commit` appear only when there is one — `commit` only on a check reported on another commit than the head. `--json-raw` prints the model |
| `pr <id> --issue` | `{"pr": <id>, "issues": ["<KEY>", …]}`. `--json-raw` is refused: the answer is read from names, and there is no server document to hand back |
| `issue <KEY> --pr` | `{"<repo>": [<pull request>, …]}`, the `pr list` shape holding only the matches. `--json-raw` is refused, as for `pr --issue` |
| a pull request | `id`, `title`, `description`, `state`, `draft`, `author`, `source`, `target`, `updated`, `reviewers`, `url`, `repository`, and — when the server reported them — `openTasks` and `mergeOutcome`. `source`/`target` each carry `display`, `id`, `default` and `commit`, the head sha of that end. `repository` is `{"project", "slug"}` as the SERVER names it, which a fork makes a different question from how you addressed it. `reviewers[].lastReviewedCommit` is the revision that verdict was cast against — compare it with `source.commit` to tell a current approval from one the author has pushed past. `mergeOutcome` is `clean`, `conflicted` or `unknown`, and is the only conflict signal a LISTING carries, the `merge` object above costing a request per pull request |
| `pr list` | `{"<repo>": [<pull request>, …]}`, the same per-repo map as before with normalised values |
| `pr diff <id>` | `{"files": [{"path", "srcPath", "hunks": [{"header", "lines": [{"type", "text", "sourceLine", "destLine"}]}], "hunksMissing"?}], "truncated", "filesListed"?}`. On Bitbucket past its diff cap, `filesListed: true` says `files` names every changed path, read from the changes list, and each file the capped diff carried no hunks for has `hunksMissing: true` and empty `hunks`. Both keys are absent when false |
| `pr comments <id>` | `{"threads": [{"id", "text", "author", "created", "updated", "resolved", "severity", "anchor", "replies"}], "truncated"}`, replies nested, plus `resolver` and `resolvedAt` on a settled thread. `anchor` is absent on a comment about the PR rather than a line, and carries `orphaned` — the only signal that an inline comment lost its place. `truncated` is `true` when `-n` stopped the walk with more on the server: the oldest threads are the missing ones on Bitbucket, the newest on GitLab and GitHub. `--json-raw` is unchanged, the one page of comment activities it always was |
| `pr commits <id>` | `{"commits": [{"id", "display", "author", "when", "message"}], "more"}`, oldest first on every host. `more` says the server had a page after this one. `--json-raw` is GitHub's one page; Bitbucket and GitLab keep no raw copy, so there it prints the model |
| `pr activity <id>` | `{"events": [{"when", "actor", "kind", "commentAction", "comment", "push"}], "cursor"}`, oldest first. `commentAction` (`added`, `replied`, `edited`, `resolved`) is present on a comment event and `push` (`from`, `to`, `added`, `removed`) on a rescope. Under `--follow` it is one event per line instead, and the newest `when` is the cursor. `--json-raw` prints the same thing: the feed is assembled from several pages and from the threads, so there is no one server document to hand back |
| an `anchor` | `file`, `side`, `orphaned`, and `line`/`lineTo`/`lineType` **only when the comment is on a line**. A comment on the FILE has no line at all and the keys are absent, so test for `null` rather than reading a number: an earlier release emitted `0` there, and replying to line 0 anchors nowhere |
| `branches` | `{"<repo>": [{"display", "id", "default", "aheadBehind", "commit", "outgoingPR"}]}` — the last three only when the server reported them |
| `board list` | `[{"id", "name", "type", "projectKey"}]`; with `--mine` also `open` and `latest` (RFC 3339), ranked, boards with nothing open omitted. `--json-raw` is the server's page, and is refused with `--mine` |
| `board show <board>` | `{"board": {"id", "name", "type"}, "sprint", "columns": [{"name", "statusIds", "issues": [{"key", "summary", "status", "type", "assignee", "points", "updated"}]}], "unplaced": [<card>, …], "total"}`, plus `sprintsMore`, `noActiveSprint`, `quickFilter` and `quickFilters` when they apply. `sprint` is `null` on kanban and with no active sprint. `--json-raw` is refused: the document is assembled from several responses |
| `repos` | `[{"repo", "name", "slug"}]` |
| `reviewers` | `{"users": [{"name", "displayName", "email", "active", "state", "tags"}], "groups": {…}}` |
| `issue <KEY>` | the issue: `key`, `summary`, `type`, `status`, `statusCategory`, `priority`, `assignee`, `reporter`, `creator` (Jira: who filed it; the reporter can be edited, the creator cannot), `labels`, `components`, `fixVersions`, `affectsVersions` (Jira's Affects Version), `created`, `updated`, `description` (the rendered text, not wiki markup), `url` (the browse link), `links`, `subtasks`, `attachments`, watch/vote counts, and `extra` keyed by the custom field ids you asked for, each value as the text prints it -- an object with an id beside its name reads as the name -- plus `extraIds`, keyed the same, holding that id (one per object of a list) for each field whose value has one. Only an Advanced Roadmaps Team is written by the id; a version or a component is written by the name `extra` holds |
| `issue <KEY> --all-fields` | `[{"id", "name", "value", "valueIds"}]`, one per custom field with a value: `id` is the field's, `value` the text the listing prints, and `valueIds` the id beside a name-and-id value's name, as `extraIds` holds it, present only where there is one |
| `issue comments <KEY>` | `[{"id", "author", "created", "updated", "body"}]`, `body` rendered like a description, oldest first. On Jira they are the newest `-n`: the server is asked newest first (`orderBy=-created`), so `--json-raw` is its answer in that order |
| `issue history <KEY>` | `{"changes": [{"when", "author", "items": [{"field", "from", "to"}], "text"}], "total"}`, oldest first. `items` on Jira and GitHub, which say which field moved; `text` on GitLab, whose history is a sentence per entry. `from`/`to` are the displayed values and are absent on a side with none. `total` is the server's count, `-1` when it did not give one, so a shorter `changes` is a truncated history. `--json-raw` hands back the one response it was read from |
| `issue query` / `issues` / `mine` | a bare array of issues, in the same shape — no `issues`/`total` envelope |
| `issue fields --type <T>` | `[{"id", "name", "required", "type", "array", "hasDefaultValue", "operations", "allowedValues": [{"label", "key", "id"}]}]`. `type` is the *item* kind for an array field; `allowedValues[].key` is which wire key carries the option (`value`, `name` or `key`), which is what a `--field` value has to be sent as |
| `issue transitions <KEY>`, or `issue transition <KEY>` with no target | `[{"id", "name", "to", "fields": [<field schema>]}]` — the whole screen, in the server's own key order |
| `issue link --types` | `[{"id", "name", "inward", "outward"}]` |
| `issue attachments` | `[{"id", "filename", "size", "mimeType", "author", "created"}]` |
| `page <id>` | the page: `{"id", "title", "space": {"key", "name"}, "version", "body"}`. `body` is the rendered text, not storage-format HTML — the adapter converts it, because which encoding a wiki stores is the adapter's fact |
| `cql <query>` | a bare array of pages, in the same shape — no `results`/`totalSize` envelope |
| `spaces` | `[{"key", "name"}]` |

Every other command is untouched. `page`, `cql`, `spaces`, `log`, `config`
and the writes that print the server's reply (see Writes) never had a model, so
`--json` prints exactly what it always printed — the server's own payload for the Confluence reads, `antler`'s own
document for `log` and `config` — and `--json-raw` prints the same thing
again (`config` refuses it: it reads no server).

**`whoami --json` is the one exception that used to be silent.** `--json` was
accepted and ignored, so a script scraping a login had to parse the text
table's `who` column — which moved when the role/source columns were added,
breaking every consumer keyed on column position. `antler whoami --json` now
emits `{"project", "organisation", "reason", "rows": [{"status", "role",
"source", "host", "login", "display"}], "config", "repos": {"project",
"names"}}`. `login` is the bare account name (`name` on Jira Data Center, the
`accountId` on Jira/Confluence Cloud, the login GitLab/GitHub/Bitbucket each
answer with); `display` is exactly the text row's `who` column, so a
consumer that wants the human-readable form still has it. A `FAIL` row still
prints its error to stderr and carries `login: ""`, `display: "see error
above"`, the same as the text table. One source filling several roles is asked
once, and one error is printed once however many rows it fails. Every row
prints, and then a run with any `FAIL` row exits non-zero, `--json` included,
where it used to exit `0` over them: `3` when a failed row could not reach its
host, `1` otherwise, after a last stderr line naming the roles (`2 of 3 roles
could not be checked: issues, code; the error is above`). There is no server
payload to fall back to here — the document is assembled from several
requests, not one response — so `--json-raw` is treated as `--json` rather
than refused.

**The model carries less than the server sent.** It holds what these commands
were formatting anyway, named once — and a field outside it is *absent*, not
renamed or moved: Bitbucket's `links` and `properties`, a branch's build status
and Sonar quality-gate key, a repo's `id` and `description`, the activity
envelope around a comment; on the Jira side, a create screen's `schema` object,
an issue's `resolution` or `timetracking`, and the ADF/wiki source of a
description. Ask for `--json-raw` when you need one, and expect that server's
own schema when you do.

**`--json-raw` is the output as it was, not one endpoint's bytes.** Where a
command always made a single request and printed that response — `pr`, `repos`,
`pr diff` — it hands the response straight back. Where it always merged several
— `reviewers` (the reviewer groups, plus a directory lookup per candidate),
`pr list` and `branches` (one request per remembered repo) — it rebuilds the
merged document, key order included. `pr comments` is a third case: one request,
but only the comment activities out of it, which is the array the old output
printed. "The old output" is the only promise that means the same thing
for all seven; "one response's bytes" would be untrue for four of them.

The Jira reads split the same way. `issue`, `issue comments`, `issue query`, `issues`
and `mine` hand their one response straight back. That response holds only the
fields the command asked Jira for: `issue` asks for a fixed list plus each
`--field`, so a custom field it was not told to name is **absent** from
`issue <KEY> --json-raw`, not unset. Name it with `--field <name or id>`, or
read every field the issue has with `issue <KEY> --all-fields --json-raw` (the
issue with every field, and a `names` map from id to name). `issue --help` says
so beside `--json-raw`, and so does the `antler_issue` tool's `json_raw`. `issue fields --type`,
`issue transition <KEY>`, `issue link --types` and `issue attachments` each
read one array out of an envelope that was never printed, so `--json-raw`
gives back that array — the document these commands have always emitted — not
the envelope.

## How a description is rendered

Jira descriptions are wiki markup, not Markdown, so `antler issue` cleans them up
before printing. What it converts:

| Markup | Becomes |
|---|---|
| `h1.` – `h6.` | the prefix dropped; the heading text on its own line |
| `* item`, `** item` | `  - item`, `    - item` (indented, one dash) |
| ` * item` (a leading space, which is what Jira's editor writes) | the same |
| `{code}`, `{code:java}`, `{noformat}` | ``` fences |
| `{color:red}…{color}` | the tags dropped, the text kept |
| `!shot.png!`, `!shot.png\|thumbnail!` | `[image: shot.png]` |
| CRLF line endings | normalised to LF |

Depth comes from the number of asterisks, never from the indent — Jira's web
editor writes every list item with one leading space, and that space says
nothing about nesting.

Everything else is passed through as its own source, which reads, rather than
being half-converted. That includes **bold** `*text*` — the asterisks stay,
because they already say "emphasis" and stripping them would lose the signal
with nothing to replace it in a pipe. Numbered `#` lists, dash lists, tables
and links are also left alone; the project's tickets contain none of them, so
converting them would be speculation.

Heading levels are not distinguished: `h1.` and `h4.` render the same way.

**Nothing is converted inside a `{code}` or `{noformat}` block.** Those hold
sample text — a shell command, a stack trace, a diff — and a line starting with
an asterisk there is a glob or a comment, not a bullet. A block opens only when
the `{code}` sits on a line of its own; one written mid-sentence is left as the
inline substitution it already was.

An attachment whose filename contains a space stays raw (`!my shot.png!`),
because the pattern that recognises an image deliberately refuses whitespace —
without that bound it reaches across ordinary prose and relabels it, and
mangled prose is worse than unprettified markup.

## Draft pull requests

Bitbucket has no `DRAFT` state — a draft is an `OPEN` PR with `draft: true`, so
`antler` filters drafts client-side. GitLab and GitHub carry a draft the same way,
as a flag on an open pull request, and are filtered the same way. `-n` bounds what is fetched *per repo, before*
filtering, so `antler pr list -n 5` can return fewer than 5 rows. Raise `-n` if a PR you
expect is missing.

Publishing one — the web UI's "Ready for review" — is `antler pr edit <id> --ready`,
and `--draft` reverses it. There is no dedicated publish endpoint in the Data
Center REST API: `draft` is simply a writable field on the same
`PUT /pull-requests/{id}` that `pr edit` already uses, so publishing carries the
identical reviewer-echo hazard described under `pr edit` below. Needs Bitbucket
DC 8.18+, which is the release that introduced draft PRs at all.

`pr merge` refuses a draft and now names the flag that fixes it.

## A pull request and its ticket

`antler pr <id> --issue` prints the issue key the pull request is for, and
`antler issue <KEY> --pr` prints the ids of the pull requests for a ticket. Both
read the link from names, not from a server-side relation: a key is an
upper-case `PROJ-123` in the source branch or the title, with no letter or
digit touching either end. `_`, `/` and `-` are separators, so
`feature/PROJ-12_fix` names `PROJ-12`.

- `pr --issue` keeps only keys whose project is one the organisation uses:
  every registered `jira.project`, plus `jira.issueKeyPrefixes` (see
  `docs/configuration.md`). That is what keeps `UTF-8` and `CVE-2024` from
  reading as tickets. It takes the branch's keys, and falls back to the
  title's only when none of the branch's survive. It refuses when neither
  names a key, and says which projects counted.
- `issue --pr` reads the newest 100 pull requests in any state per repository
  (`--repo`, as `slug` or `PROJECT/slug`, else the remembered repos) and keeps
  those whose branch or title names the key. `PROJ-1` does not match
  `PROJ-12`. One repository prints a bare id per line; several print
  `<repo> <id>`.
- Both refuse by name where the issues role is not Jira. A GitLab or GitHub
  issue is `#12` within a repository, and there is no key shape to read.

Lower case is not read as a key, so `release-2` is not the ticket
`RELEASE-2`.

## Filtering by reviewer

`antler pr list --reviewing` narrows to pull requests **you** are a reviewer on;
`--reviewer <login>` narrows to the ones someone else is. They name different
people, so giving both is refused. Both are independent of `--mine`, which
narrows by *author*.

Two flags rather than one with a "me" value, deliberately. "Whoever this
credential is" is a filter each server has in its own terms, and the adapter
answers it that way — nothing fetches your login first and hands it over.
`--mine` works the same way — see "Filtering by author" below.

The filter is **server-side or it is refused**. It is never applied after the
fetch, because `-n` bounds what is fetched *before* any client-side filtering
(the same caveat drafts carry, above) — a reviewer filter applied afterwards
would quietly under-report, and the whole value of "what is waiting on my
review" is that the answer is complete.

Not every host can express it. A host that cannot says so by name and sends no
request. Which parameter each host actually takes is measured against a real
server, never read from a published specification: this tool has been wrong in
both directions three times by trusting one.

**All three hosts answer it.** Each parameter was measured against a real
server, and the record is `tests/fixtures/prfilter/cases.json`:

- **Bitbucket** sends the indexed pair it already uses for `--mine`, with
  `REVIEWER` as the role: `role.1=REVIEWER&username.1=<login>`.
- **GitLab** sends `reviewer_username=<login>`.
- **GitHub** sends a repository-scoped search, `review-requested:<login>`. Its
  pull-request listing answers a `reviewer` parameter with every open pull
  request (measured), so the listing is not used. `review-requested` is a
  *pending* request: GitHub takes a reviewer off it once they submit a review,
  so a pull request you have already reviewed drops out, where Bitbucket keeps
  it. A search hit carries no branches or reviewers, so each one is completed
  with a pull-request read: a filtered GitHub listing costs one search plus one
  request per row, bounded by `-n`.
- For `--reviewing`, the login is your credential's own, which costs one
  identity request first on every host.

`--mine` and a reviewer flag can be combined. `antler pr list --mine --reviewer
b.dev` is your pull requests that b.dev reviews: all three hosts were measured
treating the two filters as AND. `--json-raw` sends the same filtered listing
on Bitbucket, and refuses on other hosts as it always has.

## Filtering by author

`antler pr list --mine` narrows to pull requests **you** opened, and like the
reviewer flags it is the code host's question rather than `antler`'s:

- **Bitbucket** answers it from your credential's own login, read off a
  response header, and sends the author filter `--mine` has always sent.
- **GitLab** answers it from your credential's own login (`/api/v4/user`) and
  sends `author_username=<login>`, measured against gitlab.com. It does
  not send `scope=created_by_me`: GitLab ignores `scope=` on the per-project
  issues endpoint, and on merge requests it was only ever seen returning an
  empty list, which cannot tell a working filter from one that matches nothing.
- **GitHub** answers it from your credential's own login (`/user`) and sends a
  repository-scoped search, `author:<login>`, measured on api.github.com. Its
  pull-request listing has no author filter, and filtering after the fetch would
  quietly drop whatever sits past `-n`, so the listing is not used. Each hit is
  completed with a pull-request read, as for the reviewer filters above.

A refusal comes before any request and names the host that refused.

## Seeing the code

`antler pr diff <id>` lists files with +/- counts. `--full` prints **every file's
code** with 3 lines of context; `--file <path>` prints just one. Output is bounded
by `--max-lines` (default 1500, and it tells you how many files it skipped) and
`--width` (default 140 chars per line). `--context N` widens or narrows the
surrounding code — `--context 0` shows only changed lines.

Bitbucket serves the whole-PR diff under a payload budget, and past it files are
absent from the response. It says so with the response's own `truncated`, or
with `truncated` on one file's entry; either sets `truncated` in `--json`. Two
extra reads make up for that:

- **`--file <path>`** asks the per-file diff endpoint for a file the cut diff
  left out, when either flag is set. Only if that also lacks the file does it
  answer "not in the diff", and then it calls the files it lists a partial list
  of what the server sent, not the diff. `--json-raw` emits the per-file response
  in that case.
- **The file list** is completed from the paged changes endpoint, which has no
  budget, when the response's own flag is set. Every changed path is listed; a
  file the capped diff carried no hunks for
  prints `(no hunks)` in the summary and a `no hunks` header under `--full`, and
  under `--json` carries `hunksMissing: true` with `filesListed: true` at the top
  level. `truncated` stays `true`, because hunks are still missing. If the changes
  read fails, the output is the capped diff as before, `filesListed` is absent, and
  the summary says files may be missing.

GitHub and GitLab page a pull request's files instead, and `pr diff` reads
every page, a hundred files to a page, up to 3,000 files; `--file` stops at the
page that holds its file. GitHub lists no more than 3,000 of a pull request's
files in any case, so a list that long is checked against the pull request's
own `changed_files` (one more request, only then). A list still cut where the
walk stops sets `truncated`, and the header says how much of it is shown --
`PR #<id>: 3000 of 3412 changed files  (TRUNCATED)` -- from the server's own
count: GitHub's `changed_files`, or GitLab's `X-Total` when it sent one.
`--json` carries that count as `totalFiles`, present only when `files` does not
hold every file. Neither host has a one-file diff, so a file past the cut
cannot be read with `--file`. Neither bound has been measured against a pull
request that large.

Whenever `truncated` is set on an unnarrowed diff, `pr diff` also says so on
stderr, in every output mode, `--json` and `--json-raw` included:
`antler: PR #<id>'s diff came back cut short, so it does not show every change;
read one file with:  antler pr diff <id> --file <path>`, with `(3000 of 3412
files)` after `cut short` when the server counted them. A server that cuts a
diff and sets no flag at all cannot be told from a whole diff without reading
the changes list, which `pr diff` does not do by default.

`pr comment --file` does not depend on any of those flags: when the whole-PR
diff lacks the file it asks Bitbucket's per-file diff for it before refusing,
whatever the response said, because a Data Center server was seen leaving files
out of a 601-file pull request's diff with no flag set. Its refusal lists the
files the whole-PR diff did carry, and calls them a partial list when that diff
was cut. GitHub and GitLab have no one-file diff to ask: there the anchor reads
the pages up to the one holding the file, and only a file in none of them is
refused, in those same words -- a partial list when the walk stopped short of
the end.

## Approval status

`antler pr list` shows `N/M approved` per PR (plus `, K needs-work`). `antler pr <id>` lists
each reviewer — `OK` approved, `WORK` needs work, `-` silent — and for open PRs
prints `mergeable=` with any blocking vetoes, e.g. *"You still need 1 more
approval"*. That is the repo's merge policy, not an error. The value is lowercase
`true` / `false`, or `unknown` when the check was skipped or GitHub has not finished
computing it, so a consumer greps for `true` rather than against `false`. `pr merge`
refuses an unfinished check with "try again shortly" rather than as a veto.

## Activity

`antler pr activity <id>` is what happened on a pull request: comments, replies,
edits, resolutions, verdicts, pushes, merges. Each event is printed oldest first
on one line, and a `cursor:` line comes last. Pass that cursor back as `--since`
and the next run prints only what came after it. When nothing came after it, the
cursor comes back unchanged. `antler` stores nothing, and the cursor is the
caller's to keep. It never reads or advances a seen mark either.

**Every run reads the whole feed, by design.** On Bitbucket Data Center a reply or
an edit is not an activity of its own: it changes the thread's existing activity,
which keeps the thread's original date. This was measured on nine pull requests
(2026-10-09). Paging back only to the cursor would therefore miss every reply to
an older thread. `antler` derives the reply, edit and resolution events from the
threads instead, so it reports them the same way it reports the server's own
events.

Some limits come from the server's data:

- Two edits to one comment between runs show up as one event, at the newer time.
- A deleted comment leaves nothing behind to report.
- An edit is credited to the comment's author.
- Two events in the same millisecond, split across two runs, would lose the
  second.

`--follow` repeats the read every `--interval` (60s by default, 30s at least)
and prints only new events, as NDJSON under `--json`. It exits 0 on a merge, a
decline or Ctrl-C. A failed poll prints one stderr line and the loop carries on;
the first poll failing ends the command instead. `--follow` never returns, so
`antler mcp` does not offer it. Only Bitbucket has a feed this command can read.
GitLab and GitHub are refused by name -- GitLab's notes answer `antler log`'s
quiet clock below, but not this whole-stream read.

## History and commits

`antler issue history <KEY>` is who changed what on an issue, oldest first: each
save with its author and stamp, then one `field: from -> to` line per field it
moved. Nothing is cut: a value longer than sixty characters, or of more than one
line, is printed whole under its field instead, `from:` and `to:` each on lines of
their own. It is the fastest way to answer "who assigned this to me, and when did it
go back to rework". Every tracker keeps one, in a different shape:

- **Jira** sends a changelog per save, which can move several fields at once.
  `antler` reads it embedded in the issue's own response (`expand=changelog`), one
  request, because Data Center answers `404` to the separate `.../changelog`
  endpoint (measured 2026-10-12). Values are what Jira displays: a name rather
  than an account key. Cloud documents a cap on the embedded page and is
  unmeasured; the header line says `N of M` from the server's own count, so a
  capped history reads as one.
- **GitHub** sends one event per move. Labels, assignees, the title, the
  milestone and open/closed name their field; any other event is listed under
  its own name. One page of 100 is read, and a full page says the server did
  not count.
- **GitLab** keeps history as system notes — "assigned to @x", "changed title
  from ...". Each is printed whole, as GitLab wrote it, HTML included. `antler` does not parse the sentence into fields. These
  are the notes `antler issue comments` leaves out.

`antler pr commits <id>` is the commits a pull request would merge, oldest first,
one per line: short id, author date, author, subject. Bitbucket and GitLab answer
newest first and GitHub oldest first. `antler` puts them all oldest first. One page
of 100 is read; past that, a line says the server has more, and which commits
that page holds is the server's choice — the newest on Bitbucket and GitLab,
the oldest on GitHub.

Neither command reads or advances a seen mark.

## Checks

`antler pr checks <id>` is what CI servers reported on a pull request's head
commit, read through the code host — so it needs no `ci` role, no
`jenkins.repos` mapping and no CI credential, and works for any repository the
code role reads. One line per check: its state, name, description and link,
under a summary such as `3 passed, 1 failed, 1 running`. `antler pr <id>` prints
that summary as its `checks:` line (`--no-checks` skips it); the Jenkins
`build:` line beside it is unchanged.

States are normalised to `success`, `failure`, `running`, `pending`,
`cancelled`, `skipped` and `unknown`, and only `success` reads as passed: a
check that has not finished is never counted as one. `none reported` means the
host answered with nothing; a check list that could not be read is an error from
`pr checks`, and `checks: unavailable (<reason>)` on `pr`. Each host reads
differently:

- **Bitbucket** answers from `/rest/build-status/1.0/commits/{sha}`, one or
  more pages. The repository-scoped `.../commits/{sha}/builds` reads one build
  by its key and cannot list them (measured). `INPROGRESS` reads as running.
- **GitHub** keeps two kinds of report, and both are read: commit statuses
  (what an external CI server such as Jenkins posts) and check runs (what
  GitHub Actions reports through). Two requests, then more only past 100 of
  either. A check run's verdict counts only once it is `completed`; `neutral`
  reads as skipped, `timed_out` and `action_required` as failure. `kind` says
  which a check is. A workflow triggered by both push and pull_request reports
  every job twice under one name; it counts once, as its newer run.
- **GitLab** lists external statuses and its own pipeline jobs together. A
  merged-results pipeline runs on a merge commit GitLab makes rather than on
  the head, and a fork's pipeline runs in the fork, so `antler` reads the
  merge request's head pipeline where it ran as well (measured: without it, a
  running pipeline read as `none reported`). Such a check carries the commit it
  ran on, shown as `[on <sha>]`. A job built by two pipelines on one commit
  counts once, as its newer status. A job allowed to fail still counts as
  `failure`; `manual` reads as skipped.

More than a thousand checks on one commit is an error rather than a summary of
part of them. The command reads no seen mark.

## Comments

`antler pr comments <id>` shows general threads first, then inline ones grouped by
`file:line`, replies nested, each tagged `RESOLVED` / `BLOCKER` / `ORPHANED` where
it applies. `ORPHANED` means the anchored line no longer exists after a rebase or
force-push — the comment still reads fine, the line number just doesn't point
anywhere. A thread headed `path  (file comment)` is one Bitbucket hung on the
FILE rather than on a line — there is no line number to reply against.
`--unresolved` is the quick "what's left to address" view.

Every page of the host's listing is read, up to `-n` entries of it (100 by
default; activities on Bitbucket, discussions on GitLab, and on GitHub each of
its two comment listings). When `-n` stops it with more on the server, a line
under the count says so and which threads are the ones missing --
`(first 100 read; more exist, so the oldest threads are not here -- raise -n
to read further)` -- since an empty `--unresolved` from a cut walk is not an
answer.

To comment on a line, take the number straight from the gutter of
`antler pr diff <id> --file <path>`: that number is `--line`, `+` means
`--line-type ADDED` (the default, for new code), `-` means `REMOVED`, blank means
`CONTEXT`. Bitbucket accepts a mismatched line/side pairing and silently orphans
the comment instead of erroring, so `antler` checks the anchor against the real diff
before posting and derives `fileType` for you. A bad anchor is refused with the
list of lines that would work.

`--line-to` extends the anchor to a **range**: `--line` is the first line,
`--line-to` the last, and the comment hangs on the whole span. Add
`--line-to-type` when the range ends on a different kind of line than it starts
on — a range may cross types freely (a run of additions with unchanged lines
inside it is the usual case), and only the two endpoints need naming.

A range must be contiguous *in the diff*, not merely in line numbers: both
endpoints in the same hunk, with the start first. Lines either side of a hunk
gap look adjacent and are not — the file between them is not in the diff — so
that is refused, with the reason. `--line-to` equal to `--line` is accepted and
posts the ordinary single-line anchor.

The confirmation names the span (`on src/foo.ts:40-47 (ADDED to CONTEXT)`), so
`--dry-run` and the interactive prompt both show what is about to be anchored.

## Attachments

A bug report often keeps its real content in a screenshot or an attached log.
`antler issue attachments` lists what an issue holds; `antler issue attachment-get`
fetches it.

```sh
antler issue attachments PROJ-355
```

```
PROJ-355: 2 attachments

  id              size  created     author                   filename
  2944641     205.5 KB  2026-08-25  Ann Developer            before.png
  2944643     295.4 KB  2026-08-25  Ann Developer            after.png

  fetch: antler issue attachment-get PROJ-355 --all
  into:  $TMPDIR/antler-attachments-501/PROJ-355
```

`attachment-get` kept its hyphen when it moved under `issue` (see Commands
above), and the old flat `antler attachment-get` still reaches it.

The `id` column is there because it is the only unambiguous selector: one issue
can hold the same filename twice.

```sh
antler issue attachment-get PROJ-355 --all             # everything
antler issue attachment-get PROJ-355 --name after.png # one by name (case-insensitive)
antler issue attachment-get PROJ-355 --id 2944643      # one by id
antler issue attachment-get PROJ-355 --all --max-bytes 0    # no size cap
```

With no selector it downloads a lone attachment, and refuses to guess when
there is more than one.

**Where files land.** Always in antler's own folder:
`antler-attachments-<uid>/<KEY>/` under the system temp directory (`$TMPDIR`,
else `/tmp`), on every OS. A shared `/tmp` makes that a name another account
can take first, so a folder that is a link, is owned by another account, or
that others can write is refused before anything is fetched. (Not
`$XDG_RUNTIME_DIR` on Linux: it is for small files, usually a memory-backed
filesystem a few `--all` downloads could fill.) Both `attachment-get` commands print where each file went
(`--json`: each entry's `path`); move a file yourself if you want it elsewhere.
There is no flag to choose the folder: the commands are reads that an agent
runs without asking, and a destination it could choose is one ticket text could
steer to `~` or into a clone's `.claude/`. What they leave behind is a scratch
copy the system may clear. The folder is deliberately *not* the working
directory: `antler` is often run from inside a work clone, and Jira content must
not end up committed to one by accident.

The folder is checked before anything is fetched. One that is missing is made
readable and writable by you alone (`0700`); one that is a symbolic link, is
owned by another account, or that others can write into is refused by name
(`<dir> is owned by uid N ...`, `<dir> is writable by others ...`) with what to
do about it, because anyone who can write there can plant a name for a download
to be written through.

**Re-running fetches again.** A file already there is your earlier copy of
the same attachment, and is replaced. A download streams to a `.part` sibling
and is renamed only once complete, so an interrupted fetch never leaves a
truncated file that looks whole; a `.part` left by a run that was killed is
removed first, and anything else at that name -- a link, a folder -- is
refused rather than written through. A download is never cut off for taking
long while data keeps arriving; one that receives nothing for 30 seconds fails
with `the transfer stalled: <host> sent nothing for 30s`, and running it again
starts it afresh.

**Size cap.** Anything over 100MB is skipped with a note, which keeps `--all` on
a ticket full of crash dumps from filling the disk. `--max-bytes N` changes it,
`--max-bytes 0` removes it.

This is a read: no confirmation, no `--dry-run`, and nothing on the server
changes.

### Uploading: `antler issue attach`

```sh
antler issue attach PROJ-355 tm.log                  # one file
antler issue attach PROJ-355 tm.log dump.zip         # several, in ONE request
antler issue attach PROJ-355 tm.log --dry-run        # the request, and nothing sent
```

This one is a **write**: it prompts first, naming every file and its size, and
`--yes` skips the prompt -- which is the only way to answer yes when there is
no terminal.
`--dry-run` prints the request with each file as `file=<name> (<n> bytes)`,
never its contents. The name the server is told is the file's base name.

Every path is checked before anything is read from the server, and one bad
path refuses the whole set, so a typo in the third path cannot leave the
first two uploaded. A path that is missing, not a regular file, empty, or over
100MB is refused, as is a set that comes to more than 100MB together, and so
are two paths sharing a base name: Jira would keep both under one filename,
and `attachment-get --name` could then fetch neither. An upload is allowed
longer than the 30 seconds an ordinary request gets, scaled to its size; one
that is cut off anyway says it may have landed rather than blaming the VPN,
because sending it again would attach a second copy.
The 100MB cap is `attachment-get`'s download cap, so a file this tool attached
is one it can fetch back.

The closing lines name the attachments from the server's reply, not from the
files sent. On Jira they carry the new ids, so `antler issue attachment-get <KEY>
--id <id>` fetches one back. `--json` prints the normalised result (the
attachments, and on GitLab the note's id); `--json-raw` prints the server's
own reply.

**On GitLab it is two writes.** An upload there takes one file and becomes a
*project* file that nothing on the issue shows, so `attach` uploads each file
and then posts one new note whose body is GitLab's own markdown links, one per
line and nothing else. The prompt says so, since a note notifies everyone
watching the issue. `--dry-run` prints every request, the note with
`<link from upload N>` where each link will go. `--json-raw` is
`{"uploads": [...], "note": {...}}`, each reply in the order sent. Nothing is
retried, and nothing can be undone -- GitLab's API gives a token no way to
delete an upload -- so a failure part-way names the files already uploaded,
and a failed note prints the links to post by hand. `antler issue attachments`
still lists nothing afterwards: the links are in the note. Measured on
gitlab.com, 2026-09-30.

**Refused on GitHub.** Its API has no issue upload -- the web UI's
drag-and-drop needs a browser session rather than a token -- so attach the
file there.

## Notifications

`antler log` answers "what moved while I wasn't looking". It compares each entity's
`updated` timestamp against a last-seen mark and prints only the differences —
`NEW` for something it has never marked, `UPD` for a mark that has been overtaken:

```
2 change(s) since last seen; 14 in scope, 1 watched

  NEW  PROJ-402      Device list filter resets on refresh
                     In Progress · 1h ago
                     https://jira.example.com/browse/PROJ-402

  UPD  PR #823       Refactor the form infra
                     acme-web · 1/2 approved · 1d ago
                     https://code.example.com/projects/ACME/repos/acme-web/pull-requests/823
```

It answers a second question from the same collected rows: not what moved, but what has stopped
moving, and whose turn it is. A stalled entity produces no change, so it is invisible to the first
question — Bitbucket's own notifications are unreliable enough that a mention, an assignment or a
fresh comment routinely goes unread, and a PR can sit for days with its author believing the ball
is on you:

```
3 change(s) since last seen; 2 on others, 1 on you; 14 in scope, 3 watched

  UPD  PR #921      PROJ-379 fix job schedules sort field to name
       acme-web · 1 approval · 2h ago

  waiting on others (quiet > 48h)
  WAIT PR #864      ACME-1657 job results grid
       bob.reviewer · quiet 4d · 3 blockers of yours unanswered · never pinged
  WAIT PR #857      ACME-1622 contacts read-only mode
       a.developer · quiet 2d · 1 thread of yours unanswered · pinged 2d ago

  waiting on you (quiet > 24h)
  YOU  PR #918      PROJ-405 shared password form
       ann.developer · quiet 3d · 2 open threads from others · never pinged

  mark seen with:  antler log --seen
  chase one with:  antler log-ping acme-web/864
```

**How the quiet clock is derived.** Quiet time is measured from the last thing that actually
happened, which is not the same as the pull request's `updatedDate`. **Bitbucket does not bump
`updatedDate` for a comment or for a reviewer's verdict** — measured rather than read: one
pull request's `updatedDate` said 14:57:48 while its newest comment had been posted at 16:34:52.
A row discussed all afternoon therefore read as untouched since morning, and was chased for a
silence that was not there. So on a forge that keeps an activity feed, `log` reads it:

- **`waiting on others`** measures from the newest activity by *anybody*, then from a recorded
  chase if that is newer still: `now - max(updated, newest activity, pinged)`. Their silence
  started when the last thing happened, whoever did it.
- **`waiting on you`** measures from the newest activity that is **not yours**:
  `now - max(updated, newest activity by anyone else)`. Your own last move cannot make their
  question fresher, and a reply of yours must not silence a debt you have not settled. A ping is
  not read here at all, because chasing somebody else says nothing about work you owe, and letting
  it suppress your own queue would be exactly the wrong behaviour.
- **A forge with no activity feed** — and a fetch that fails — leaves the clock on `updated`,
  exactly as before. A baseline is not worth failing a read for.
- **GitLab keeps no activity feed**, so on a GitLab code host `log` assembles one from a merge
  request's notes and approvals: every comment and reply, every resolved thread, and every
  approval or unapproval GitLab recorded as a system note, each with its own stamp. Other system
  notes (a push, a retitle) are left out, which costs nothing, since the clock never reads earlier
  than `updated`. It costs three requests per quiet merge request: one page of discussions for the
  threads, one page of notes read newest first so a long merge request's latest events are never
  the ones left out, and the approvals. This follows GitLab's documentation; it has not been
  measured on a server.

The `pinged ...` / `never pinged` text still prints on rows in both buckets regardless: the ledger
is reported everywhere, it just only moves the clock in the one.

The change list above reads the same maximum, so a row lands in one half of the report or the
other and never in both: a pull request whose only news is a comment now shows up as `UPD` rather
than as a stale row nobody has been told about. Its `updated` in `--json` stays the server's own
value; the activity stamp is reported beside it as `activity`.

Who holds the ball comes off the PR payload `log` already fetched, at no extra request:

| role | my reviewer status | ball | who is named |
|---|---|---|---|
| author | any | them | `reviewers` |
| reviewer | `UNAPPROVED` (or absent) | me | the author |
| reviewer | `NEEDS_WORK` | them | the author |
| reviewer | `APPROVED` | them | the author |
| neither (watched) | n/a | them | the author |

`NEEDS_WORK` and `APPROVED` both mean you have played your move: they owe fixes, or they owe the
remaining approvals and a merge.

`waiting on others` are chase candidates. `waiting on you` is the mirror, and the more useful half
on a bad week: it names the PR you have been sitting on. You should answer faster than you can
expect someone else to, so the two thresholds differ — 48h for them, 24h for you:

```json
"notif": {
  "staleHours": { "them": 48, "me": 24 }
}
```

`--stale H` overrides both for one run without touching the config.

Rows past the threshold say what is actually open, at no extra request where the forge has an
activity feed: the comment threads are the `COMMENTED` entries of the feed the clock above already
fetched. Where it has none — or where that fetch failed — the threads are fetched on their own
instead, one request per waiting row and no longer capped at eight. Either way the count is
`3 blockers of yours unanswered` or `2 threads of yours unanswered` in
`waiting on others`, `2 open threads from others` in `waiting on you`. That last count is every
unresolved thread someone else opened, including one you already replied to — resolution is their
action, not yours, so a thread you answered stays open until they close it; the phrase is what's
open, not what's waiting on your reply. A failed fetch degrades silently to no phrase: the row is
still right about its bucket, it just says less.

`antler log ping <ref>` records that you chased something out of band — a chat message, a hallway
ask — which is the one fact the clock cannot derive on its own. It writes local state only, exactly
like `log watch`, same file, same ref grammar (a full `<source>:<local>` ref, a ticket key, `<repo>/<pr-id>`, or a bare PR id).
Recording a ping moves the quiet baseline forward immediately, but only in `waiting on others`, the
bucket it is meant for: the row drops out of the report the moment you run it, and the
`pinged 2d ago` text only comes back once the threshold elapses again *from the ping*. In
`waiting on you` the mark is still recorded and still printed, but it does not touch that bucket's
clock: chasing somebody else is not evidence about your own queue. That is intentional: a chase
buys silence on what THEY owe for one more interval, not a permanent dismissal, and never a
dismissal of what YOU owe. `antler log unping <ref>` clears it early. A mark whose entity has moved since the ping
has done its job and is pruned automatically on the next `antler log` run whose stdout is a terminal -- a piped
or `--json` run, such as a poller's, leaves it for the person to see. A mark on something that
has left scope entirely -- a merged PR, say -- is not judged and so is not pruned; it stays in the
file until removed with `antler log unping`.

**Jira rows are excluded from both buckets in v1**, deliberately: `log`'s Jira scope is every
open issue assigned to you, and a backlog ticket assigned to you is quiet by nature, not stalled.
Telling the two apart needs the ticket's `statusCategory`, which `log` does not fetch today —
deferred, not overlooked.

`--json` carries the waiting report as one `waiting` array — both buckets together, `ball` a field
on each row (`"me"` or `"them"`) alongside `quiet_ms` (a duration in milliseconds),
`pinged` (ISO 8601, `null` for none), `who`, `ref`, and `notes` once
enriched — plus `stale_hours`, the thresholds that were actually in effect for that run. A row
whose activity feed answered also carries `activity`, the newest stamp on it by any actor, in ISO 8601 like `updated`; it is
added after the keys that were always there, and omitted entirely when nothing answered.

**Scope** is derived, not configured: open Jira issues assigned to you, open PRs
across the remembered repos that you authored or were asked to review, and
anything pinned with `antler log watch`. Watch takes a full ref, a ticket key, `<repo>/<pr-id>`,
or a bare PR id (which uses this checkout's `origin` when it is one of the
remembered repos, else the first of them). A `<repo>` holding a slash
is taken whole, so `group/project/7` keeps its group; a bare slug joins the
configured project. The key stored is the same however many organisations the
run binds. Pinning is how you follow
a ticket that isn't yours; `antler log unwatch` drops it.

**Marks** live in `~/.local/state/antler/seen.json` (`$XDG_STATE_HOME` honoured,
`$ANTLER_STATE` overrides), and it holds refs and timestamps only, no ticket content. It
is written through a temp file and `chmod 600`. If it is missing or corrupt,
`antler` says so on stderr and carries on as if nothing had ever been seen; a
notification bookkeeping file is never allowed to fail a read.

It is not the only thing in that directory. Everything `antler` keeps there is
what cannot be fetched again, which is why clearing the cache never touches it:

| Path | What it is |
|---|---|
| `seen.json` | the seen marks, a ref and a timestamp each, and beside them the refs `antler log watch` pinned and the ping ledger |
| `seen.json.v1.bak` | the v1 file's bytes, written once, before its first save as v2 (below) |
| `pins.json` | every clone `antler context --init` wrote a marker into on this machine, so `./install.sh` can enable its organisation's plugin there |
| `drafts/` | text typed in `antler tui` for a write that did not go out, one file each, mode 0600 -- only what was above the scissors line, never quoted context (see docs/antler-tui.md, "The `$EDITOR` flow") |
| `queue/` | the copies of files a queued write will send, checked against their digests before it is sent |
| `approvals.jsonl`, `approvals.jsonl.1`, `approvals-pending/` | the approval log, written by the `antler-approval-log` hook rather than by `antler`, and only when `approvalLog` is switched on; the hook reads `$XDG_STATE_HOME` and not `$ANTLER_STATE`, so these stay under `~/.local/state/antler` when the rest has moved |

Keys were migrated from v1 (`jira:KEY`, `pr:PROJ/repo/123`) to v2 refs
(`<source>:KEY`, `<source>:PROJ/repo#123`), because a v1 key names a KIND and
not which server answered — see [Entity refs](#entity-refs). Every mark
reader and writer routes through the one loader that migrates a v1 file in
memory on read, so a save is the only thing that ever turns a v1 file into a
v2 one. **The first such save backs up the v1 bytes to `seen.json.v1.bak`,
once**, before writing v2: a build from before v2 refs reads only v1, and
that backup is the one faithful copy to point such a build back at.
`doctor.sh` warns when it finds a v2 `seen.json` paired with a PATH `antler`
that cannot answer `__write-commands`, which is how it recognises such a
build.

Two things advance a mark:

- **reading the thing** — `antler issue <KEY>` and `antler pr <id>` mark that one entity,
  but **only when stdout is a terminal**. A piped or `--json` read leaves the marks
  alone, so a background agent reading tickets cannot silently consume the change
  list you haven't looked at yet.
- **`antler log --seen`** — marks everything currently in scope. Being explicit, it
  applies through a pipe and with `--json` too.

The same marks badge the **list** views. `antler pr list`, `antler mine`, `antler issues` and
`antler issue query` put a four-column marker in front of every row, so "have I already
looked at this one?" is answerable from the list itself, without opening each
row or running `antler log` alongside it:

```
  NEW #904    [OPEN    ] PROJ-421: Prevent deleting a user's last authentication...
               Ann Developer (ND) | PROJ-421-authentication-instrument | updated 2026-08-26
               1/8 approved
        https://code.example.com/projects/ACME/repos/acme-web/pull-requests/904
  UPD #869    [OPEN    ] Feature/ACME-542 dev job results part 1
               ...
      #892    [OPEN    ] Feature/ACME-1352 dev get journal file get support file ...
               ...

  NEW never opened  ·  UPD changed since you read it
```

A blank marker means seen and unchanged. The legend prints only when at least
one row is marked. No JSON output carries a badge, under `--json` or
`--json-raw` — the marks are local, and neither flag is reporting local state.

**Listing never advances a mark.** A list tells you a thing moved; only opening
it — `antler issue <KEY>`, `antler pr <id>`, in a terminal — is you saying you have
read it. Were it otherwise, scrolling `antler pr list` once would empty `antler log`
permanently, which is the very question the badge exists to answer.

Nothing here touches the server: `log watch` / `log unwatch` / `log ping` /
`log unping` / `--seen` are local-state writes, unrelated to Jira's own watchers
(`antler issue watch`) or Bitbucket's (`antler pr watch`), and they need no confirmation.

## Field mappings

`antler fields` moves a deployment's custom-field name-to-id map between machines —
`export` writes it, `import` installs it.

This is a different `fields` from `antler issue fields`, which lists what a Jira
issue type requires before it can be created — that one talks to the server
every time; this one is about a mapping already resolved on *this* machine.

```sh
antler fields export                        # the resolved organisation, to stdout
antler fields export --org acme             # a specific organisation
antler fields export -o acme-fields.json    # to a file instead
antler fields import acme-fields.json       # install it on this machine
antler fields import acme-fields.json --force # replace a profile of the same name
```

**Export** reads every custom field Jira reports (`GET /rest/api/2/field`),
keeps only the ones shaped `customfield_<n>`, and writes them under the
organisation resolved from config (or `--org`) as a small profile fragment —
`schema: 2`, a `name`, and one organisation's `defaults.jira.fields` block.
That read is served from `~/.cache/antler/jira-fields-<source>.json` whenever the cache is
under a day old, so an export can be built from cache and propagate a stale
map — a field added to the deployment moments ago may not appear until the
cache file is deleted or the day is out. Built from cache is true of the
network only, not the credential: the command opens the Jira client eagerly,
so the Keychain PAT is read before the cache is even consulted, and a
missing or invalid one still fails the export even when nothing was going to
reach the network.
Field names are lowercased and spaces become underscores, matching how a
`--field <name>` lookup keys them. It refuses when nothing resolves to an
organisation, since the fragment would have nowhere to say it belongs.

**Import** reads a fragment written by `export`, validates it, and writes it to
`~/.config/antler/profiles/<name>.json` — the same directory every other profile
on this machine is discovered from. It refuses: a document carrying any key
outside this exact shape (schema/name/one organisation's field block — a
fragment that also re-pointed a host, or anything else, is rejected rather
than partially trusted), a document that isn't schema 2, a `name` that is
empty or not a bare file name (no path separator, not `.` or `..` — the
document came from somebody else's machine, so `name` is untrusted), an
organisation this machine's profiles don't declare, an organisation mapping no
fields, a mapping key containing a space (a lookup key is lowercased with
underscores, never spaces), or a value that isn't shaped `customfield_<n>`. A
profile already installed under that name is left alone unless `--force` is
given.

**The import is a replacement, not a merge.** Config layers merge one level
deep (`Effective.mergeUnder`), so an imported fragment's `jira.fields` block
**replaces** the organisation's whole field map rather than merging into it
entry by entry. A hand-trimmed fragment therefore *supersedes* whatever
mapping that organisation already had — it is not additive. `antler fields
export` always writes the complete map it resolved, so the normal round trip
(export on one machine, import on another) is unaffected; only a fragment
edited by hand before importing can lose entries silently. Either way, the
result is still an **override with a server fallback**: a name absent from the
installed mapping still resolves the slow way, through `GET
/rest/api/2/field`, exactly as if nothing had been imported.

The same one-level-deep merge bites the other direction too. A `jira.fields`
block hand-written into `~/.config/antler/config.json` outranks every profile
layer — that file is loaded before the organisation's own defaults and its
overlays, and `mergeUnder` keeps what a more specific layer already said — so
a single entry there **replaces the imported fragment's whole field map**,
not just the one name it names. `import` still reports success and `antler
config` still shows the imported file sitting on disk; the map an issue
command actually resolves against is silently just the user's own handful of
entries. `import` warns when it can see this coming — it checks whether
`~/.config/antler/config.json` itself declares a `jira.fields` block and names
the keys in it if so — but the warning is a courtesy, not a merge: move an
override you want to keep into the fragment before importing it, or drop it
from the user config file, rather than expecting the two to combine.

Neither command mutates Jira, Bitbucket or Confluence — both write only to
local disk — so neither prompts for confirmation and neither takes `--yes`,
the same class as `antler context --init`/`--clear` and `antler issue attachment-get`.

## Packs

A pack is a directory of organisation profiles and Claude Code plugins,
installed from git or from a downloaded `.zip`/`.tar.gz` into
`~/.config/antler/packs/<name>/`. What goes in one, how it is validated and how
to make one is in [docs/configuration.md](configuration.md#packs); this is the
command reference. `antler` makes no network call for a pack: `git` fetches
with your own credentials, and an archive is downloaded by whatever you like.

`pack add`, `pack update` and `pack remove` write only to this machine, but
they change which organisations every later command resolves against and
which hosts your tokens are sent to, so **they go through the write gate**:
each prints a summary, asks at a terminal (`yes` or `y`), and **refuses
without a terminal unless `--yes`** — before anything is fetched. `--dry-run`
prints the summary and changes nothing. They print text only; `--json` has no
document for them, and under it the summary goes to stderr. `pack list` is a
read, and an MCP tool (`antler_pack_list`); the other three are not.

### `antler pack add <source>`

`<source>` is a git URL, a local git repository, or a `.zip`, `.tar.gz` or
`.tgz` file.

| Flag | Does |
|---|---|
| `--ref <branch-or-tag>` | the branch or tag to track (git only); without it, the remote's default branch |
| `--sha256 <hex>` | the archive's published sha256, 64 hex digits, checked before anything is extracted (archive only) |
| `--force` | replace an installed pack of the same name, or install an older or equal version of a file pack |
| `--yes` | install without asking; required when stdin is not a terminal |
| `--dry-run` | validate the pack and show what it declares; install nothing |

The summary names the pack, its version and origin (`git <url>@<ref>, commit
<8 hex>` or `file <name>, sha256 <12 hex>`), every organisation and overlay,
every source with its kind, host and credential key, every project as
`<name> -> <organisation>  roots <a, b>` (the clones its organisation's
plugin is enabled in), every plugin — marked `(hooks, mcp)` when it ships
hooks or an MCP server — and the marketplace it is registered under, any
warnings, and — when it replaces an installed copy — `changes since
<version>`, one line each (`+`, `-`, `~`), a project's changed roots
included. A project binding further organisations reads `<name>  primary <o>,
also <o2>  roots <a, b>`, and a project added or removed with them says
`also [<o2>]` after its roots. A project binding an organisation the pack
does not declare -- one already installed, as its primary or under `also` --
gets a warning naming that organisation, each of its sources with its host,
the roots they will be read in, and the `org-<o>` plugin (and its
ancestors') `./install.sh` will enable there. A
source whose host moved is always said with where its credential key goes:

```
    ~ source example-jira  host jira.example.invalid -> jira2.example.invalid  (credential key example-jira-pat will be sent to jira2.example.invalid)
```

An organisation that [extends another](configuration.md#an-organisation-that-extends-another)
is listed as `<org> (extends <parent>)`, and every source the pack's
organisations use but the pack does not declare -- inherited through
`extends`, or named in their own `roles` -- is listed under `reaches`, with
the host and credential key your token would go to and the organisation and
file it comes from:

```
  organisations  example-backend (extends example-company)
  sources        (none)
  reaches        (sources this pack's organisations use but do not declare)
    example-backend issues  example-jira  jira.example.invalid  key example-jira-pat  (from example-company, ~/.config/antler/packs/example-company-pack/profiles/company.json)
```

A pack whose organisation extends one nothing installed declares is refused
-- install the parent's pack first -- with the reason `antler context` would
give (`organisation "example-backend" extends "example-company", which no
profile declares ...; example-backend does not resolve; install the profile
or pack declaring it first`).

It ends `INSTALL pack <name> into <dir>?`. After the swap:

```
installed pack example-pack 1.0.0 into ~/.config/antler/packs/example-pack
run ./install.sh to register its plugins (marketplace example-pack) in the clones that use them
```

The second line appears only when the pack has plugins. The refusals worth
knowing, each with nothing installed:

| Message | Means |
|---|---|
| `refusing to write without confirmation (stdin is not a terminal).` | no terminal and no `--yes`; said before any fetch |
| `<source> has no antler-pack.json at its root; is it a pack?` | not a pack |
| `<dir> is a directory but not a git repository; make it one, or pack it as a .zip or .tar.gz` | a plain directory is not a source |
| `pack <name> is already installed (<origin>, <version>); update it with antler pack update <name>, or replace it with --force` | the name is taken |
| `pack <name> <version> is already installed; --force reinstalls it` / `... is older than the installed ...` | a file pack that is not newer |
| `pack <name> cannot be installed:` then `credential key "<k>" is claimed by source ... at host ... and by source ... at host ...` | [one credential key, one host](configuration.md#one-credential-key-one-host) |
| `<kind> "<x>" is already declared by pack <other> (...); two packs may not declare one name` | two packs, one name |
| `<file>: sha256 is <got>, not the <want> that was expected; do not install it` | the archive is not the published one |
| `pack source <url> carries a password in its URL, which antler would record and print; remove it and let a git credential helper supply it (git help credentials)` | a password in the URL, found by its text, so a URL Go cannot parse is caught too; every message prints the URL without its user name or password |
| `pack <other> cannot be read, so its credential claims cannot be checked; update antler or antler pack remove <other>` | a pack this `antler` skips cannot even be read for the keys it claims; `profile import` says it too, but only for a profile it would write that declares a credential key |
| `--ref names a git branch or tag, and <file> is an archive; leave it out` / `--sha256 checks a downloaded archive, and <source> is a git source; leave it out` | the flag does not fit the source |

Any other refusal names the file in the pack that failed, relative to the
pack's root.

### `antler pack update [name]`

Fetches a git pack's origin, and when its tracked branch or tag has moved,
stages the new commit, validates it, shows the same summary ending `UPDATE
pack <name> into <dir>?`, asks, and swaps. With no name it does every git
pack in turn and asks for each; answering no to one prints `pack <name> was
not updated` and moves on.

| Flag | Does |
|---|---|
| `--yes` | update without asking; required when stdin is not a terminal |
| `--dry-run` | fetch into a scratch copy and show what would change; the installed clone is not touched |

```
pack example-pack is up to date (1.0.0 at ddd344b8)
updated pack example-pack 1.0.0 -> 1.1.0
run ./install.sh to refresh its plugins (marketplace example-pack) in the clones that use them
```

The third line appears only when the pack has plugins. Among the `changes
since` lines, an organisation that changed what it declares says so on a
line of its own, because every organisation extending it moves with it:

```
    + organisation example-backend  extends example-company
    ~ organisation example-backend  extends example-company -> example-division
    ~ organisation example-company  roles issues=example-jira code=example-bb -> issues=example-jira
```

and the summary ends with a `warning:` line for every installed organisation
outside the pack that extends one of the pack's: `organisation
"example-team" (<file>) extends example-company from this pack; its roles and
defaults follow this pack's`, or, when the update drops or re-parents that
organisation, `... and will not resolve after this update: <reason>`. A first
`pack add` names them too, before it asks: `organisation "example-team"
(<file>) extends example-company, which this pack declares; its roles and
defaults will follow this pack's`, or, for one that does not resolve until
the pack arrives, `... does not resolve now, and extends example-company,
which this pack declares; it will resolve again through this pack, with its
roles and defaults` -- each ending `; ./install.sh will enable org-<a> in its
clones` when the pack ships the organisation plugin of one of its parents.
Each of those lines also ends `; its projects are enabled in <name> (<roots>)`
for every project the organisation serves, because a parent pack changes what
loads in those clones as much as in its own projects'.

A pack installed from a file is refused when named — `pack <name> was
installed from file <file>; download a newer archive and run antler pack add
<newer file>` — and, when
every pack is updated, skipped with `pack <name> was installed from file
<file>; skipped -- download a newer archive and run antler pack add <newer
file>`. A
failure on one pack of several is printed and the rest are still tried; the
command then exits 1 with `<n> of <m> packs were not updated`. It takes no
`--ref`: to track another branch or tag, `antler pack add <url> --ref <new>
--force`.

### `antler pack list`

One row per installed pack — name, version, origin, installed date — with its
plugins and profiles beneath, and a `(no manifest)` row for each other
directory a profile was read from (your profiles directory, each
`$ANTLER_PROFILE_PATH` entry):

```
  example-pack       1.0.0    git https://git.example.invalid/acme/acme-pack.git@HEAD 2026-10-15
    plugins  org-example-org
    profiles example
    behind by 1 commit as of 2026-10-15; antler pack update example-pack
```

The `behind` line is counted from the clone as the last fetch left it —
`pack list` never fetches; `./doctor.sh` and `pack update` do. A pack that
cannot be read is still a row, with an `error` line saying why, and so is one
an interrupted update left only as an `.old-` copy. With none installed it
says `no packs installed.` and how to add one. `--json` emits the rows (see
`CHANGELOG.md` for the shape); `antler context --list --json` carries the
same rows as `packs`.

### `antler pack remove <name>`

| Flag | Does |
|---|---|
| `--yes` | remove without asking; required when stdin is not a terminal |
| `--dry-run` | show what would be removed; remove nothing |

The summary lists the organisations, overlays, sources, projects and plugins
that go with the pack and ends `REMOVE pack <name> <version>?`. Before the
question, a `warning:` line names every installed organisation outside the
pack that extends one of its organisations and so stops resolving with it:
`organisation "example-team" (<file>) extends example-company, which goes
with this pack; example-team will not resolve until something declares
example-company`. Then `removed pack
<name>`, and, when it had plugins, `run ./install.sh to unregister its
marketplace <name> and its plugins`. A name that is not installed is refused
with the names that are. `antler profile remove` refuses a profile that came
from a pack, naming the pack, since a pack goes as a whole.

`antler profile import --force` and `antler profile remove` ask nothing, so a
replacement or a removal that would leave an installed organisation broken --
its parent renamed, dropped or re-parented -- is refused instead, naming each
one: `organisation "example-team" (<file>) would stop resolving: <reason>`,
then `update or remove the organisations that extend it first`. Importing the
re-pointed child alongside its parent, in one `antler profile import`, goes
through.

## GitLab: one source, three roles

A source of `"kind": "gitlab"` can fill `issues`, `code` and `wiki` at once. It
is the first kind that can, and the reason is GitLab's own: a project is the
container for all three, so the issues and wiki roles address the **same
project list the code role does** — the `repos` setting of the `gitlab`
section. There is no second list to configure.

```json
{ "gitlab": { "repos": ["group/subgroup/project"] } }
```

### Naming an issue

An `iid` is per project — `#42` exists in every project GitLab hosts — so an
issue is named the way GitLab itself prints it:

```
antler issue group/subgroup/project#42
antler issue 42            # or #42, against the one configured project
```

A bare number against **more than one** configured project is refused, with the
full forms listed. Guessing which project a number belongs to is how somebody
comments on the wrong issue.

### What refuses, and why

Everything below is refused **by name**, before a request, rather than sent and
answered with a 400 — or worse, quietly answered with the wrong set.

| Asked for | What happens | Why |
|---|---|---|
| `antler issue query "<JQL>"` | sent as GLQL, verbatim | GitLab's query language is GLQL, not JQL; the server's own 400 names what it could not read. `antler issues` / `antler mine` are the portable way to narrow a listing |
| `--sprint` on `antler issues` | refused | GitLab's nearest concept is an iteration — a different vocabulary, not modelled |
| `--sort key`, `--sort assignee`, `--sort status` | refused, with the orderings GitLab has listed | GitLab orders by none of the three |
| `antler issue link`, `antler issue vote`, `antler issue unvote` | refused: **Jira-only** | Jira has a vote (`hasVoted` says whether *you* cast it) and typed links; GitLab and GitHub have emoji reactions, and GitLab's related issues are paid-tier |
| `antler issue attachments`, `antler issue attachment-get` | refused | An upload is a project file linked from the description; there is no per-issue attachment list and no id to fetch one by |
| `antler issue attach` | works, as N uploads and one note | An upload is a project file nothing on the issue shows until a note links it; see "Uploading" above |
| `antler issue transition` to anything but closed/opened | refused, with the two listed | GitLab has no workflow. `Close` and `Reopen` are the only moves |
| `antler cql` | refused | The wiki has no CQL and no per-project search. Matching every page client-side would look like search and behave like a crawl |
| a custom field by name | *absent*, not an error | GitLab has no custom fields, and absent is already what a name that does not resolve means |
| `antler issue link`, `antler issue vote`, `antler issue unvote` | refused on the capability, before anything is opened | related issues carry no link *type*, and an award emoji is a reaction rather than a workflow vote |
| `--field` on `issue create` / `edit` / `transition` | refused | there are no custom fields and no transition screen to coerce against |

`antler issue`, `antler issue comments`, `antler issues`, `antler mine`, `antler spaces`,
`antler page` (by slug or `--title`), `antler whoami`, `antler status` and `antler show`
all work. So do all seven code-host reads and the ten pull-request writes,
which predate this. **The wiki stays read-only** — `antler` has no wiki write
command for Confluence either, and does not invent one for a single vendor.

**Writes: seven work, three are Jira-only.** `create`, `edit`, `transition`,
`comment`, `assign`, `watch` and `unwatch` all go through GitLab's own API.
`link`, `vote` and `unvote` are not offered: they are Jira's, and the refusal
says so.

**All seven work, end to end, and have been run against a real server.** On
2026-09-21 one issue was created on a GitLab project and then commented on,
assigned, edited, subscribed, unsubscribed and closed through `antler` -- and
the result read back off the server to confirm each one landed.

A command whose Jira path needs a field SCREEN takes a different route here,
because there is no screen to read: `create`, `edit` and `transition` each
have a model path for a tracker without one, and `--field` (and
`--resolution`) refuse rather than being silently dropped. `create --parent`
has a GitLab route of its own, a GraphQL work-item create (see `issue create`
above; not yet measured live).

### How a listing reaches a tracker with no query language

`antler issues` and `antler mine` build their filter in **two forms** from the same
flags: the structured one every tracker can answer, and the JQL rendering of
the same thing. Whichever the role can take is what is sent — a tracker that
declares the raw-query capability gets the JQL it always got, byte for byte,
and one that does not gets its own API's parameters and never sees a clause it
cannot parse.

Neither form is derived from the other, deliberately. Deriving the JQL from
the structured query would be a JQL generator, and deriving the structured
query from JQL would be a JQL parser; both are a second implementation of the
filter, and the failure mode of either is a listing that quietly answers a
different question.

The line above the listing says which was used — `jql: ...` on Jira, and
`filter: project=… assignee=me state=open sort=updated` elsewhere. That line
exists so "why is this issue missing" has an answer, so it names what was
actually asked rather than a language nothing ran.

"Assigned to me" is `tracker.Query.Mine` rather than a login the CLI looked
up first: both trackers have it as a first-class filter of their own
(`currentUser()` in JQL, `assignee_username` on GitLab, resolved by the
adapter from the credential it already holds).

### Two things measured, not read

Both would otherwise produce a plausible and wrong reading, and both were taken
from gitlab.com rather than from the documentation — the precedent being that
GitLab's documented `line_code` example was wrong.

- **`X-Total` is absent on large result sets.** GitLab stops counting past a
  threshold and omits the header entirely, so a big project's issue list
  arrives with no total. `antler` prints what arrived and says the server did not
  count; reading an absent header as zero would print `0 matching; showing 20`.
- **`GET .../notes` is the activity stream.** "changed the description",
  "added a label" — each arrives as a note flagged `system: true`, and GitLab
  itself draws the line with its own `user_notes_count`. `antler issue comments`
  shows the human notes and counts those. A confidential (`internal: true`)
  note is **kept**: the credential was allowed to read it, and hiding what the
  server was willing to show is a different decision from filtering
  bookkeeping.

### A feature that is switched off, and the two ways it says so

This is the first thing most people meet, because a project that has never used
issues usually has them disabled — and the two features do not report it the
same way. Measured, not read:

| Asked | With the feature disabled |
|---|---|
| a wiki page, or the wiki listing | `403 Forbidden` |
| the issue list | `200`, an empty array, `X-Total: 0` |
| one issue | `404 Not Found` |

The 403 is indistinguishable from a credential lacking scope, so `antler` names
both possibilities and does not guess. The empty list is worse: it is
indistinguishable from a project that simply has no issues, which is what a
reader would act on. So whenever an issue list comes back empty — or one issue
comes back 404 — `antler` asks the project itself, and says plainly when the
feature is off:

```
issues are disabled for <group>/<project>, so it has none to show.
  enable them in the project's settings, or point antler at another project
```

That second request happens only on those two dead ends. A project that really
has issues never pays for it, and if the probe itself fails the original answer
stands.

## Confluence Cloud: the v1 REST API

Every Confluence read goes through Confluence's v1 REST API: `/rest/api` on
Data Center, which has no other, and `/wiki/rest/api` on Cloud -- one adapter,
`pkg/wiki/confluencev1`, with the base path its contract gives. Cloud also has
a v2 API, `/wiki/api/v2`, and marks v1 endpoints deprecated: asked
anonymously on 2026-11-30, `/wiki/rest/api/space` answered `200` with
`Deprecation: Wed, 1 Mar 2023` and `Warning: 299 - "Deprecated API, will be
removed on Mon, 31 Mar 2025"` (`tests/fixtures/setup-detect/answers.json`),
still answering eight months past that date. No other v1 endpoint was
measured for the header.

What antler asks a Cloud site, and the v2 request that would replace it:

| Command | v1 request on Cloud | v2 equivalent (documented, never measured) |
|---|---|---|
| `spaces`, the TUI's spaces list | `GET /wiki/rest/api/space` | `GET /wiki/api/v2/spaces`, paged by cursor |
| `page <id>` | `GET /wiki/rest/api/content/<id>?expand=body.storage,version,space` | `GET /wiki/api/v2/pages/<id>?body-format=storage`, then `GET /wiki/api/v2/spaces/<id>` for the space's key and name |
| `page --title` | `GET /wiki/rest/api/content?title=…&spaceKey=…` | `GET /wiki/api/v2/pages?title=…&space-id=…`, after `GET /wiki/api/v2/spaces?keys=…` turns the key into an id |
| `page attachments` | `GET /wiki/rest/api/content/<id>/child/attachment` | `GET /wiki/api/v2/pages/<id>/attachments` |
| `cql`, the TUI's search of a space | `GET /wiki/rest/api/content/search?cql=…` | none: CQL has no v2 endpoint |
| `whoami`, `auth test`, setup's sign-in check | `GET /wiki/rest/api/user/current` | none: v2 has no current-user endpoint |
| `setup detect confluence` (anonymous) | `GET /wiki/rest/api/space?limit=1` | `GET /wiki/api/v2/spaces?limit=1` |

`page attachment-get` downloads from the link the attachment listing gives
(`/wiki/download/...`), which is not a REST endpoint.

None of them has moved, for three reasons. The v2 equivalents are
Atlassian's documented shapes, which no Cloud site has answered antler with,
and a published contract has been wrong here before (GitLab's documented
`line_code` example; Atlassian documents a `/rest/api/3/search` that answers
`410`). `--json-raw` on `spaces`, `page` and `page attachments` is the
server's own document, so it would change shape. And `page` would cost two
requests where it costs one. When Atlassian does remove one, the command
reading it fails with the server's HTTP error naming the path -- antler reads
no non-2xx answer as an empty one -- and the move is one adapter behind the
same `wiki.Wiki` interface, measured against a live site first. Data Center
is unaffected either way.

## Credentials

`antler auth` manages the credentials `antler` authenticates with. Eight verbs:

| Command | Does |
|---|---|
| `antler auth list [--json] [--all]` | one row per configured credential: where it lives, its kind, the account it authenticates as, and the host it is bound to |
| `antler auth test [<source>] [--all]` | one authenticated request per credential; reports the identity it came back as |
| `antler auth add <source> [--account <email>]` | prompts for a token and stores it; for Atlassian Cloud, names the site and asks for the account email first unless `--account` gives it. It answers in the name typed -- a source, or the credential key `auth list` shows -- and a credential other sources share is said to be shared once, under that name (`acme-jira uses the credential it shares with acme-confluence`), so `auth test acme-jira` tests it against Jira. A source still on an example's placeholder host is refused before any prompt, naming the `antler setup edit` that replaces it; so is one whose credential key another source names at another host -- refused when a profile is installed, only warned about at load -- since a token is sent only to the host it is stored for: storing it would take it from the other (`auth setup` stores it for the first source, and says the other cannot use it) |
| `antler auth remove <source>` | deletes one from the vault |
| `antler auth setup [--force] [--all]` | prompts for whichever are missing, or record no host and would be refused at their source's — what `setup-tokens.sh` used to do. One bound to another host is left alone, saying where it is bound, unless `--force`. Enter at a prompt skips that credential; an Atlassian Cloud one asks for your account email first, and `--force` keeps the email already stored. One still on an example's placeholder host is skipped with the `antler setup edit` that replaces it |
| `antler auth migrate [--dry-run] [--verify] [--prune] [--all]` | copies credentials out of the OS credential store into the vault |
| `antler auth export -o <path>` | a passphrase-wrapped copy of the whole vault |
| `antler auth import <path>` | merges such a copy back in |

`list` and `test` are reads. The rest write only to local disk — never to Jira,
Bitbucket, Confluence or GitLab — so none of them prompts for confirmation or
takes `--yes`.

### Scoped to the resolved organisation

`list`, `test`, `setup` and `migrate` act on the credentials the **resolved**
organisation's roles actually use, not on every credential every discovered
profile declares. In a [project binding several
organisations](#a-project-binding-several-organisations) that is every bound
organisation's: the rows are in bound order, the primary's first, then by
source name within each organisation, then -- under `--all` -- everything
outside. `list --json` names, on each row, the `organisation` that uses it
(`""` for a credential no bound organisation uses), and a bound organisation
that does not resolve, or whose configuration cannot be built, is named on
stderr -- as not included, or under `--all` as listed outside the project
(or, for one no installed profile declares, as having no credential to
list).
The lines naming the scope say "the resolved organisation or project".
`--for acme auth test` used to iterate every profile on the
search path, so it exited 1 on a healthy machine over a credential `acme`
never touches — `antler auth test` now checks only what `acme` resolves to.
`--all` is the escape hatch back to the whole inventory, and `list --json`
marks every row `inScope` so a script can tell which is which. A source
sharing a credential key with a resolved one (one Atlassian Cloud API token
serving both a Jira and a Confluence role) counts as in scope too. When
resolution itself fails, every verb behaves as if `--all` were given, so
nothing is hidden on a machine that cannot resolve at all.

### Where a credential lives

An encrypted vault at `~/.config/antler/credentials.enc`: AES-256-GCM, mode 0600, a
fresh nonce on every write. The 32-byte key is the one item `antler` keeps in the
operating system's own credential store, under the service name `antler-vault-key`.

A vault rather than one keychain item per source because a credential is three
things — a token, the account it authenticates as, and the scheme (`bearer`,
`basic` or `private-token`) — and a keychain item models a string. Before this,
the account had to live in config, where it was a fact about the server rather
than about the credential.

**Reads fall back to the old per-source items.** A credential the vault has
never heard of is looked up in the OS credential store under its `credentialKey`,
exactly as before, so an installation that has not migrated keeps working. A
fallback read never copies the credential into the vault: relocating secrets
without being asked is not something this tool does. `antler auth list` shows which
credentials are still only in the old store, and `doctor.sh` reports it as a
pending migration. A credential read that way names no scheme, so the source
chooses it: `private-token` for GitLab, `basic` for Jenkins and for any source
whose contract is a Cloud deployment, `bearer` otherwise.

### Bound to the host it was stored for

Each credential in the vault records the host it was stored for, and is sent
to that host only: a request for another is refused before anything leaves,
naming the credential and both hosts. `auth add` and `auth setup` record the
host their prompt names; `auth list` shows it as `bound to https://<host>`,
and `--json` as `boundHost` (`""` for a credential that records none).

A credential stored before the binding existed records none. It is sent only
to a host the configuration in your own home directory gives it — your
profiles and installed packs, with `$ANTLER_CONFIG`, `$XDG_CONFIG_HOME`,
`$ANTLER_PROFILE_PATH` and `$HOME` ignored — and bound there on that first use,
so an ordinary install needs no step. Otherwise the refusal says to re-run
`antler auth setup`, which asks again for exactly the unbound credentials their
source's host would refuse. A credential bound to another host is not offered
for replacement: setup names the host it is bound to and the one asked for,
and rebinding takes `antler auth setup --force` or `antler auth add <source>`
— because under a redirected configuration the host setup names may itself be
the redirected one. The full rule is in
[`configuration.md`](configuration.md#one-credential-the-host-it-was-stored-for).

### Migrating

```sh
antler auth migrate --dry-run      # what would be copied; changes nothing
antler auth migrate                # copy; the originals are left alone
antler auth migrate --verify       # copy, then compare each copy to its original
antler auth migrate --verify --prune   # ...and only then delete the originals
```

`migrate` **copies and never deletes**. `--prune` is the only thing that
deletes, and it refuses without `--verify` in the same run — deleting the only
other copy of a credential on an unchecked assumption is the mistake the whole
path is shaped to avoid. Verification compares SHA-256 digests rather than the
values, so a mismatch can be reported without either credential being formatted
into a message.

### The rail

No credential is written to disk in plaintext, passed as a process argument,
printed, or logged, and there is no environment-variable fallback.

Concretely: **there is no `--token` flag on any verb**, and there will not be
one. A value passed as an argument is in the shell history and in every process
listing on the machine for the life of the call. `add` and `setup` prompt with
terminal echo off and **refuse outright when stdin is not a terminal**, so an
agent cannot supply a credential at all — that is deliberate, not an oversight.
`export` is wrapped under a passphrase you type rather than under the vault's
own key, so the key the OS holds never travels.

On macOS the same rail is why storing the vault key drives `security(1)`'s own
prompt over a pseudo-terminal: `security` takes a password as a flag or at a
prompt, and piping to it silently stores an empty password.

## Writes

`pr create`, `pr edit`, `pr approve`, `pr needs-work`, `pr unapprove`, `pr merge`,
`pr decline`, `pr reopen`, `pr comment`, `pr watch`, `pr unwatch`,
`comment resolve`, `comment unresolve`, `comment edit`, `issue create`, `issue edit`,
`issue transition`, `issue comment`, `issue link`, `issue assign`, `issue watch`,
`issue unwatch`, `issue vote`, `issue unvote`, `issue attach`, `ci rebuild`,
`ci run` and `ci abort` mutate state the whole team sees -- 28 commands, the same set
`antler __write-commands` emits -- so:

- every one **prompts for confirmation**; `--yes` skips the prompt and is
  **required** when stdin is not a terminal (scripts, CI, AI agents), which makes
  every unattended write deliberate;
- `--dry-run` prints the exact request and sends nothing — no `--yes` needed;
- under `--json` or `--json-raw`, the confirmation summary, the prompt, the
  `--dry-run` request lines and `--yes given; sent.` go to stderr, so stdout
  holds exactly one document and `... --yes --json | jq` parses. A `--dry-run`
  sends nothing and prints no document. `issue assign`, `watch`, `unwatch`,
  `vote`, `unvote` and `transition` are answered 204 with no body, so `--json`
  re-reads the issue and prints it in the `antler issue --json` shape;
  `pr watch`/`unwatch` has no read to re-ask, so it prints `{"id", "repo",
  "watching"}`. `--json-raw` prints the server's own reply, and an empty reply
  prints nothing at all. A `--dry-run` sends nothing and so prints no document: its request is
  on stderr. Without either flag every line stays on stdout, as before;
- built-in refusals: non-OPEN PRs, drafts, self-approval, and PRs the server says
  cannot merge. `pr merge` reads the PR `version` and passes it, so it cannot race
  a concurrent update;
- on Bitbucket, `pr approve`, `pr needs-work` and `pr unapprove` address you
  by your user **slug**, which differs from the login for an e-mail-style or
  mixed-case one: the slug the pull request lists beside your login, else the
  user directory's. When neither names it -- an account the directory hides,
  or a directory this PAT may not read -- the review goes by the login, as it
  always did, with `antler: warning: no user slug for "<login>" ...` on
  stderr, and `--dry-run` shows the path chosen;
- a write the server answers with a **`301`, `302` or `303` redirect is not
  followed**: followed, it would be re-sent as a `GET` without its body and
  that answer reported as the write's. Instead the command fails with
  `redirect not followed: ...`, naming the status and where the redirect
  pointed, and says nothing was written: the source's host or path is wrong,
  usually a proxy or a moved context path. A `303` is the one worded
  otherwise -- HTTP defines it as "done, the result is over there" -- so it
  says the write may have landed. A **`307` or `308` to the same host and
  scheme is followed**, sending the same method and body again with the
  credential (GitHub answers a write to a renamed repository this way); one
  to another host, or from `https` to `http`, is refused the same way, and
  nothing was written. `ci rebuild`, `ci run` and `ci abort` hand a redirect
  back to be judged instead, as their section says;
- a write answered **`502`, `503` or `504`** says it may have landed, names
  the status, and is never retried: that status usually comes from a proxy
  in front of the server, which may already have acted on it. Read the target
  back before sending it again;
- a write the server **accepted whose answer then did not finish arriving**
  -- the body stalled, was cut off or ran past the 30-second limit after a
  `2xx` status line -- says so (`no answer to a write: <host> accepted it
  (HTTP <n>); its answer did not finish arriving ... Do not send it again`)
  and exits `1`: it landed, and only its answer was lost;
- `issue create` validates against Jira's create metadata **before** posting.
  A project can require custom fields — on one deployment, `customfield_11100`
  (Committed: Yes/No) on Task/Story, `customfield_10804` (Product) plus a
  description on Defect — so run
  `antler issue fields --type <name>` first and pass them with `--field id=value`.
  That screen names every field as well as identifying it (`Product
  customfield_10804 string`): the deployment is what declares which fields a
  workflow needs, and an id on its own is not an answer anyone can act on.
  `--field` takes either: `--field Product=...` resolves the name against the
  screen's own fields, case aside, and a name two fields share is refused with
  both ids. `--field parent=KEY` is `--parent`. To see which custom fields an
  existing issue uses, `antler issue <KEY> --all-fields` lists every one with a
  value, by name and id (Jira only).
  A sub-task is filed in its **parent's** project: `--parent OTHER-7` with no
  `--project` plans the create in `OTHER`, whatever the configured default is,
  and a `--project` naming a different one is refused, naming both. When the
  project is the configured default, the confirmation says so.
  `--parent` under a type that is not a sub-task hangs the new issue off an
  epic, and how depends on the deployment the source's contract declares
  (never its host). **Cloud** has one hierarchy field, `parent`, on every type
  (Epic Link is retired there), so the key goes in `parent` as a sub-task's
  does. **Data Center** keeps `parent` for sub-tasks, so antler reads the
  parent's type first (a read, before the confirmation): an `Epic` parent is
  set through the **Epic Link** custom field, resolved by name on that type's
  create screen as `--field` resolves one -- its id differs per server -- and
  a create screen without it is refused by name. Either way the create is one
  request, and the confirmation names the field the parent goes in. A parent
  that is neither (a Data Center parent that is not an epic, under a type that
  is not a sub-task) is refused as before, listing the sub-task types.
  `--field "Epic Link=..."` beside `--parent` is refused rather than letting
  one overwrite the other. The parent's-project rule above is a sub-task's
  only: an issue under an epic stays in `--project` or the configured
  default, whichever project the epic is in, and with neither it is refused
  for naming no project rather than borrowing the epic's. Neither create has been measured live: Cloud
  withholds create permission from the account it was measured with, and the
  Data Center server it was measured on took no test writes, so both rest on `--dry-run`
  request-shape tests and on reads (a Cloud standard-type issue reads back with
  `parent = <epic>`; a Data Center create screen lists Epic Link).
  Option values are checked locally, so a typo returns the valid list, not a 400.
  `--related-to <KEY>` (repeatable) links the new ticket to an existing one;
  `--link-type` picks the link type, default `Relates`. The first link rides in
  the create's own `update` block, so a bad link type fails the create instead of
  leaving an unlinked ticket behind. Jira takes only one link there, so each
  further `--related-to` is a separate request after the create. If one of
  those fails, the error names the created key and prints the `antler issue link`
  command for every link still missing; do not re-run the create. `--dry-run`
  prints each of those follow-up requests too, with `<new key>` in place of the
  key the create would return.
- `issue create --parent <ref>` on **GitHub** files the new issue as a
  sub-issue of `<ref>` (`#50`, or `owner/repo#50` for a parent in another
  repository of the same owner). It is two writes, because GitHub has no parent
  field on an issue: the create, then `POST .../issues/<parent>/sub_issues`
  naming the new issue by its database `id` -- not its number, which that
  endpoint does not take. The parent is read first, so a missing parent (or a
  pull request) refuses with nothing filed. If the attach fails after the
  create landed, the error names the issue that was filed: attach it in the web
  UI, and do not run the create again, which files a duplicate. On Jira
  `--parent` is a field in the create itself (above).
- `issue create --parent <ref>` on **GitLab** files the new issue as a child
  work item of `<ref>` (`#42`, or `group/project#42`) in **one** write.
  GitLab's REST `/issues` has no parent field: the hierarchy is a work-item
  feature, so this is a GraphQL request to the instance's `/api/graphql` --
  antler's first GraphQL mutation, sent through the same gate and the same
  HTTP path as every other write. Before the confirmation, one GraphQL read
  (`project.workItemTypes` for the new issue's project, `project.workItems(iid:)`
  for the parent's) resolves the parent's work-item global id
  (`gid://gitlab/WorkItem/<id>`) and the child type's
  (`gid://gitlab/WorkItems::Type/<id>`), so a missing parent or a type the
  project lacks is refused with nothing filed, and the prompt names the
  parent's title and the type. The write is `workItemCreate` with
  `namespacePath`, `title`, `workItemTypeId`, `descriptionWidget`,
  `assigneesWidget` (the login resolved to `gid://gitlab/User/<id>`) and
  `hierarchyWidget.parentId`. The child is a **Task** unless `--type` names
  another of the project's work-item types: on GitLab's free tier Task is an
  issue's only child type. `--labels` is refused beside `--parent` (GraphQL
  takes labels by id); add them afterwards with `antler issue edit --add-label`.
  A GraphQL refusal arrives as HTTP 200 with an `errors` list, and both the
  response's and the mutation's own are read as failures. `--json` prints the
  work item the mutation returned (`id`, `iid`, `title`, `webUrl`,
  `workItemType`), not REST's issue.
  **The live measurement is pending.** Every request shape above is written
  from GitLab's GraphQL documentation and graded only by `--dry-run`
  request-shape tests; until a create has been run and read on a sanctioned
  personal project, GitLab does not declare the sub-issues capability,
  and the confirmation says the route is unmeasured.

**Editing an issue that already exists** is `antler issue edit`, a PUT against the
same `fields` block the create path builds. Fields are validated against that
issue's own edit screen (`GET .../editmeta`), which is not the create screen — a
field you can set at creation is not always editable afterwards, and the refusal
lists what is. `-s`, `-d` and `--field id=value` set values; `-d -` reads stdin.

Labels come in two forms because the plain one is destructive: `--labels a,b`
**replaces** the whole list, while `--add-label` / `--remove-label` (both
repeatable) ride in Jira's verb-based `update` block and leave the other labels
alone. Jira rejects a field named in both halves of the request, so combining
`--labels` with either is refused locally.

**Linking issues that already exist** is `antler issue link`, which POSTs to
Jira's `/rest/api/2/issueLink`. It does not edit either issue, so it works when
one of them is closed and its edit screen no longer offers the links field.

`antler issue link A B [--type NAME]` records **A as the outward side**, so the
command reads as the sentence Jira will store: `--type Blocks` on `A B` means
"A blocks B", and B shows "is blocked by A". Direction is silent when wrong, so
`antler issue link --types` prints every configured type as that sentence plus its
inverse. `--type` defaults to `Relates`, matching `issue create --link-type`.

`--remove <KEY>` deletes the link instead. It resolves the link id by reading the
issue's own links, refuses when there is none, and when a pair is linked more than
once it lists them and asks for `--type` rather than guessing which to drop. Adding
a link that already exists is refused too, so a repeated command is not a duplicate.

**Transitions** work the same way: `antler issue transitions <KEY>` (or
`antler issue transition <KEY>` with no target, the older spelling) is
read-only and prints the moves available from the current status plus the fields
each requires (`Fix Done` wants `description` + `customfield_10804`; `Won't Fix`
wants a `resolution`). You can name the transition or its destination status.
A workflow validator can still demand a field that the screen marks optional, and
neither the listing nor `--dry-run` can see that. When Jira refuses with a 400
naming such a field, the error gives the field's name and the exact retry:
the flags already given, followed by `--field "<Name>=<value>"` for each
missing field.

**`pr create`** defaults to the current git branch, targets the repo's default
branch, and titles the PR from the branch's last commit. It refuses with the exact
`git push` line if the branch was never pushed. It adds the server's default
reviewers and never adds you — but this repo also has reviewer *groups*
(`dev-all` = 9 people) that Bitbucket may only apply through the web UI, so pass
`--reviewer-group dev-all` if a created PR looks short-handed. The confirmation
shows who will be requested; the result shows who actually landed on the PR. Pass
`-d -` to give it a description from stdin — it is easy to forget, since the
confirmation line says nothing about one. `--draft` opens it as a draft rather than
ready for review, instead of a create followed by `pr edit --draft`; the
confirmation then says `CREATE a DRAFT pull request`.

On GitLab and GitHub it opens a merge request or pull request the same way,
targeting the project's own default branch. Neither reports default reviewers
to `antler` or has reviewer groups, so `antler` adds none — the server may still add
its own, from CODEOWNERS or approval rules — and `--reviewer-group` is refused
by name before anything is sent (on `pr edit` too).

**`pr edit`** repairs an open PR after the fact: `-t` retitles, `-d` (or `-d -`)
replaces the description, `--reviewer`/`--reviewer-group` add people without
dropping anyone, and `--ready`/`--draft` flip its draft status. Merged and declined
PRs are refused. Whatever you omit is echoed
back unchanged — which is load-bearing, not politeness: on `PUT /pull-requests/{id}`
Bitbucket reads an **omitted `reviewers` as "clear the list"**, so a PUT carrying
only a description silently strips every reviewer; a pull request has lost
all eight of its reviewers that way.
`pr edit` always re-sends them; never hand-roll this PUT, and verify the outcome with
`antler pr <id>` instead of trusting the write's own response. On Bitbucket the author
is never sent as a reviewer, since Bitbucket refuses one; anyone else already on the
PR stays, whoever runs the edit. GitLab and GitHub let an author review their own
pull request, and an author who does stays on it.

GitLab is the opposite case: its `PUT` is a patch, and `reviewer_ids` in it
**replaces** the whole set. So `pr edit` sends the field only when the edit changes
who is on the merge request -- a retitle or a new description sends none -- and
when it does, every login has to resolve to a GitLab user first. One that does not
(the directory does not know it, or the lookup fails) refuses the whole edit,
naming the login, before anything is sent: a list without it would take that
reviewer off. `pr create` on GitLab refuses the same way, under `--dry-run` too:
a merge request opened without a reviewer you named is a review nobody was asked
for.

**People are printed first name first.** Both directories store `Developer, Ann (ND)`,
which reads badly in a list scanned by first name, so every human print flips it to
`Ann Developer (ND)` — the `(ND)` marker stays, since it separates internal accounts
from partner ones. `--json` is untouched and still carries the server's own string.

**Reviewer tags** live in the config, so a whole review crew is one flag:

```json
"reviewers": {
  "ann.developer": ["fe", "all"],
  "bob.reviewer": ["fe", "all"],
  "c.tester": ["fe"],
  "d.writer": ["qa"]
}
```

`--reviewer-tag fe,qa` (repeatable, comma-separated) adds everyone carrying any of
those tags. Unknown tags fail with the list of known ones. It works on both
`pr create` and `pr edit`, and composes with `--reviewer` and `--reviewer-group` —
`--reviewer-tag fe --reviewer c.tester` requests the crew plus that one person,
deduped, never including you.

`all` is **a tag like any other**: define it to pin who actually does reviews, which is
usually a subset of everyone worth tagging. Only when nobody carries an `all` tag does
`--reviewer-tag all` fall back to meaning "everyone tagged".

**`antler reviewers`** lists every candidate — the repo's server-side reviewer groups
plus everyone tagged in the config — and looks each login up: `live`, `dead` (the
account was removed; the login survives but has no mail address) or `unknown` (the
directory will not resolve it). A dead login makes Bitbucket reject an entire
`pr create` with a 409 `InvalidPullRequestReviewersException`, so `pr create` and
`pr edit` warn about non-`live` logins before sending. The warning never blocks:
some accounts the pull-request API accepts are invisible to `/users`. Confirm a
login with **`antler users <fragment>`** — it searches logins, display names and mail
addresses. Two login shapes coexist on this server, `firstname.lastname` and
`initial.lastname` (`ann.developer`, `c.tester`); when one is rejected, try
the other.

### `antler __write-commands`

Prints the write set as JSON, for a harness that wants to gate writes:

```json
{
  "version": 1,
  "commands": [
    {"path": ["pr", "merge"], "aliases": ["pr-merge"], "scope": "shared"},
    {"path": ["issue", "transition"], "aliases": ["issue-transition", "move"], "scope": "shared"},
    {"path": ["log", "watch"], "aliases": ["notif-watch"], "scope": "local"},
    {"path": ["fields", "import"], "aliases": [], "scope": "config"}
  ]
}
```

Hidden, like `__complete`: it answers a program, not a person. It is derived
from the same registry the command tree is built from, so it cannot describe a
command that does not exist or miss one that does, and it answers even when no
organisation resolves — a gate runs before every command, including on a machine
whose config is ambiguous.

`scope` is `shared` (mutates Jira/Bitbucket/GitLab), `local` (writes only to
this machine's disk) or `config` (`fields import`, most `auth` verbs,
`profile import`/`profile remove`, `pack add`/`pack update`/`pack remove` and
`config set`/`config unset`: local, but each changes how every later command
resolves or authenticates here). Of the `local` and `config` commands only the
three `pack` writes ask for confirmation; see [Packs](#packs). Reads are not
listed; absence means it does not write.

### The write guard: `antler __guard`

`--yes` proves someone is at a terminal, not that they agreed to this
action, and a harness permission rule saved for one write (`Bash(antler pr:*)`)
covers every verb under it. So in Claude Code each Bash call, each tool of
antler's MCP server and each write-queue tool first goes through
`hooks/antler-write-guard`, a POSIX `sh` front, which runs `antler __guard` with
the hook's payload on stdin. The plugin arms it (`.claude-plugin/hooks.json`);
`install.sh` only links it into `~/.claude/hooks`, and ends by saying it is not
armed and the `settings.json` entry that would arm it (`./doctor.sh` prints it
too). Hidden, like `__write-commands`: it answers a program. `./doctor.sh`
also asks each antler the front would ask whether it answers `__guard`, and
names the one to rebuild when none does.

What it answers:

- **Asks** about a shared write carrying `--yes`, and a `config` write
  (`fields import`, `auth`, `__snapshot`) however spelled: the person sees that
  action, not a rule covering its neighbours.
- **Says nothing** about `--help` and `--dry-run`, which send nothing, and a
  shared write without `--yes`, which antler itself refuses when the Bash tool
  gives it no terminal. Nor about a line naming no antler at all: that costs
  one process and nothing else.
- **Approves** a line it can prove writes nothing -- antler reads and queries,
  `--help`, `--dry-run`, piped through `jq`, `head`, `tail`, `grep` or `wc` at
  most, perhaps after a bare `cd` -- every tool of antler's own MCP server, which serves reads
  only, and the queue's tools by exact name, since the queue asks the person
  itself. Never approved: `antler tui`, `antler mcp` (each waits on a stdin
  nothing answers) and `antler setup detect` (it probes whatever host it is
  given), nor a former name or a path to an antler other than the one asked.

It judges with the write set and the parser compiled into the binary it runs,
so it reads no configuration and answers even when yours will not load. It
reads `antler` as the shell does in the ways that matter: across a line
continuation (a backslash before a newline, which the shell joins), through `sudo`,
`env`, `sh -c` (and `sh -c --`), `eval`, `$(...)`, `<(...)` and `>(...)`, a
substitution in double quotes or inside a word (`--msg=$(...)`), a quoted
heredoc fed to a shell (`bash <<'EOF'`; fed to `cat` or `git` it stays prose), text
fed to a shell as its script -- a here-string (`bash <<<'...'`, `bash 0<<<'...'`),
a pipe (`|` or `|&`) into a shell (`echo '...' | sh`, `| bash -s`, `| /usr/bin/env
bash`, `| busybox sh`, `| BASH`, `| csh`, `| $SHELL`, or a `-c` string whose own
shell reads that stdin), `source <(...)`, `. <(...)`, `sh < <(...)`, or output
written into `>(sh)` -- read as a command line when the line spells it out and
asked about when an expansion, a command or a file supplies it and anything on
the line names antler, a command substitution whose output the shell runs as a
command line (`eval "$(...)"`, `sh -c "$(...)"`, `$(...)` as the command) asked
about when its text names antler as a program -- except `antler completion
<shell>` alone, antler's own script, which `source <(antler completion zsh)` or
`eval "$(antler completion bash)"` runs with no question (the bare word
`antler` only: `./antler completion zsh`, a path to another one or another
spelling is asked about, since nothing says what that binary prints) -- a path, a
`.exe`, any letter case (a case-insensitive filesystem runs `ANTLER`),
quoting split across the name (`an''tler`,
`$'antler'`); an antler fed its arguments by `xargs` or `parallel` is always
asked about, and so is one whose command an expansion supplies (`antler $ARGS`,
`antler issue $KEY`). It also asks about any line that names one of the write
queue's slash commands (`/antler-approve`, `/antler-queue`, … as the mod
registers them), after taking out a quoted heredoc's body: typed into a
session's terminal by `tmux send-keys` or a relay, such a command decides as if
the person had typed it (docs/write-queue.md, "Who decides"). What it does not read -- an alias, a variable holding the name,
another language's string, a glob or brace list that spells it -- is listed in
`internal/guard`'s package comment, with why.

The front asks, in order, `$ANTLER_WRITE_GUARD_BIN`, the `antler` on PATH, then
`$CLAUDE_PLUGIN_ROOT/bin/antler`, and takes the first answer that opens with
the line `antler __guard 1`, which it asks for with `--front` and takes off. An
older antler refuses `__guard`, and a stand-in that exits 0 says nothing, so
neither counts. When none answers, every call that mentions antler is blocked
(exit 2, with the reason) and every other call passes. With none found at all
-- a plugin installed from a git URL brings no binary -- the block names the
install routes (Homebrew, a release archive, or `./dev/build-go.sh` then
`./install.sh` in a checkout). With one that cannot answer, rebuild it
(`./dev/build-go.sh` in its checkout, then `./install.sh` if it is not on
PATH; for the plugin's own copy also `claude plugin update antler`; one from
Homebrew or an archive, upgrade it); `./doctor.sh` names which antler to
rebuild, and gives the PATH one blocking weight while the guard is armed even
when a later one answers, since agents' lines run the PATH one. `--list-writes` is the queue's
question -- which writes a compound line holds, as JSON -- and exits 1 when no
antler answers it.

### The approval log

**Off unless you switch it on:**

```sh
antler config set approvalLog true    # start recording
antler config unset approvalLog       # stop (the file already written stays)
```

`approvalLog` is read from your own config file and nowhere else (no profile,
project config or marker can set it); anything but `true` is off, and off the
hook reads nothing and writes nothing. See docs/configuration.md, "The
approval log switch".

Switched on, `hooks/antler-approval-log` records every Bash prompt a person
answered yes to, in every project, as one JSON line in
`$XDG_STATE_HOME/antler/approvals.jsonl` (default
`~/.local/state/antler/approvals.jsonl`, mode 0600). Past 10 MiB the file is
renamed to `approvals.jsonl.1`, replacing the one before, and a new one is
started, so it holds at most about 20 MiB. It is evidence for routing more
commands away from a prompt later -- a read the write guard could prove, an
allow rule, a skill naming the spelling to use -- and it changes nothing itself:
it approves nothing, denies nothing and prints nothing.

An approval is a prompt (`PermissionRequest`) followed by the command running
(`PostToolUse`, or `PostToolUseFailure` when it exited non-zero; the entry's
`outcome` is `ran` or `failed`). A command that ran with no prompt before it --
approved by the guard, a settings rule or the mode -- is not logged, and
`PermissionDenied` forgets the prompt. The two halves pair by session, agent and
exact command; a prompt left unanswered for a day is forgotten.

Each entry carries `approved_at`, `asked_at`, `session_id`, `agent_id`, `cwd`,
`permission_mode`, `tool` (`Bash`), `command` and `outcome`. Values that look
like credentials -- an `Authorization`/`Bearer` value, `user:password@` in a URL,
a `--password`/`--token`/`--secret`/`--api-key` value, a `TOKEN=`-style
assignment, `curl -u user:pass`, a header named like `X-API-Key` or
`PRIVATE-TOKEN`, `mysql -pSECRET`, `docker login -p`, `sshpass -p`, `aws
configure set aws_secret_access_key`, an npm `_authToken`/`_auth` -- are masked
as `***` before anything is written. Masking matches known shapes; a secret in
any other shape is written as typed. The log never leaves the machine. The
plugin registers the hook; a copy installed by `./install.sh` without the plugin
needs the four events wired in `~/.claude/settings.json` by hand, and
`./doctor.sh` prints those entries once the log is on (while it is off it says
nothing about the hook).

## Replayed and recorded answers

`$ANTLER_HTTP_REPLAY=<dir>` answers every read from recorded responses in
`<dir>` instead of a server -- the test suite, `antler tui --fixtures` and
`dev/tui-walk.py` run on it -- and `$ANTLER_HTTP_RECORD=<dir>` sends reads to
the server and writes each answer into `<dir>`. Every write is refused while
either is set.

Either can be set by something other than you: a cloned repository's
`.claude/settings.json` can set environment for every command an agent runs
there. So every command run under one says so, once, on stderr, before it
does anything else:

```
antler: replaying recorded responses from <dir>; nothing here came from a server
antler: recording every server response to <dir>
```

stdout is unchanged, so `--json` is still one document. Over MCP the line
comes back beside the tool's answer (`antler also said (stderr)`). `antler tui`
leads its status row with `REPLAY: not live` or `RECORDING` instead, because
its stderr is the screen; the hidden `__` commands, which reach no server, say
nothing. Seeing the line when you did not set the variable means the answers
on screen are not your server's: find what set it before acting on any of
them. `docs/architecture/rails.md` (B6) has the threat model.

## MCP

`antler mcp` serves every `antler` **read** as an MCP tool over stdio. It is what
`.claude-plugin/mcp.json` declares, so installing the plugin gets the tools, the
skills and the write guard together; a bare `install.sh` still gets the command
line and loses only discovery. The plugin starts it through
`.claude-plugin/antler-mcp`, which looks where the write guard looks --
`$ANTLER_WRITE_GUARD_BIN`, then `PATH`, then the plugin's own `bin/antler` --
and runs the first that is there (the guard goes on past one too old to answer
`antler __guard`; the launcher does not ask), and, with none, exits saying what
to install (the server's log in `/mcp`
shows it). The plugin carries no binary of its own when installed from a git
URL: install `antler` first (README, "Install").

```sh
antler mcp        # speaks JSON-RPC on stdin/stdout; not something to run by hand
```

**Every call resolves from the server's own directory.** The server is one
process per session, started where the session began, so a tool answers for
that directory's project and organisation, whoever calls it. Claude Code
reports that directory as the MCP roots and never changes them -- not after a
`cd`, not for a subagent in its own worktree (measured 2026-11-10 with a
logging server: `roots/list` at each call, no `roots/list_changed`, and no
directory in a call's `_meta`) -- so `roots` would add nothing over the
server's own working directory. A caller elsewhere passes `for`, or runs
`antler` in a shell. Serving reads from the plugin's hooks, which do see the
caller's directory, is the alternative, and is not built.

The tool list is **generated from the same registry** the command tree, the
shell completions and `antler __write-commands` come from. A tool therefore cannot
describe a command that does not exist, cannot drift from the command it is
named after, and a read added later becomes a tool without anybody remembering
it.

### What is exposed

Every read, minus three:

| Excluded | Why |
|---|---|
| `tui` | it never returns — a TUI waits for keystrokes an MCP client cannot send |
| `completion` | its output is a shell script |
| `mcp` | starting a second server on the same stdio would deadlock the first |

Each tool is named `antler_<command>` with the noun kept (`antler_pr_list`,
`antler_issue_comments`). Parameters come from the command's own arguments and
flags, plus four that are persistent root flags rather than anything a
subcommand declares: `for` (which becomes `--for`), `max_chars`, `json` and
`json_raw`. No command's own parameter may share one of those names
(`TestNoCommandParameterIsARootParameter`): the organisation parameter was once
called `project` and silently replaced every command's own `--project` (a Jira
or Bitbucket project key), so no tool could reach another project. A parameter
the schema does not list is refused by name, never dropped.

Whatever a command writes to stderr beside a successful answer -- `pr list`'s
"stopped at -n", a profile warning -- follows the answer as a second text
block, so the first block is the command's output exactly.

A command that exits non-zero comes back with `isError` set. When it printed
an answer first -- `whoami` prints every row, then exits `1`, or `3`, over a
failed one -- that answer is still the first block, its stderr follows, and
the last block says the exit code (`antler exited 1; the first block is what
it printed before it failed`). One that printed nothing comes back as its
stderr alone.

**`json` defaults to `true` here and to `false` on the command line.** That is
the one place the tool surface deliberately differs, and the reason is the
consumer: a program wants the normalised model, and a text rendering wrapped in
a JSON string is the worst of both. Pass `json: false` for the human rendering.
`json_raw: true` sends `--json-raw` instead: the server's own payload. Reach
for it when the model drops what the next step needs -- a description's wiki
markup (headings, lists) to edit and write back, or a field the server sent and
the model does not carry. The server sends only what it was asked for, so
`antler_issue`'s `json_raw` says which fields that is and how to ask for a
custom one.

### What is not exposed, and what to do instead

**No write command is a tool.** Over MCP there is no terminal, so the
confirmation gate's refusal cannot be answered, and `hooks/antler-write-guard` is a
Claude Code mechanism an arbitrary host does not have. A write reached this way
would land on neither rail.

So the server's instructions say to shell out to `antler` for a write, and
`antler_write_commands` returns the same document `antler __write-commands` emits —
every writing command and how far its write reaches. An agent can discover the
write surface precisely, and still cannot invoke any of it from here.

**Nor is a flag that turns a read into a write.** `--seen` (`antler log`),
`--init`, `--clear`, `--tracked` and `--force` (`antler context`, `antler
config`) mutate even though the
bare command only reads, so those parameters are dropped from the tool schema
and a call naming one anyway is refused before it runs.

### How a call runs

A tool call builds the command line it means and runs it **in process**, through
the same entry point the CLI uses. Two consequences worth knowing:

- A tool cannot answer differently from the command it is named after, because
  it *is* that command.
- The terminal answer is false, so the seen-mark rail holds: an MCP read never
  advances the marks, and cannot consume the change list its human has not seen.

A non-zero exit comes back as a tool error carrying what the command said — "Is
the VPN up?" rather than "exit 1". A JSON-RPC error is reserved for the protocol
being used wrongly, which is a different audience.

### The protocol

JSON-RPC 2.0 framed as newline-delimited JSON, which is MCP's stdio transport —
not the `Content-Length` header framing LSP uses and that it is most often
confused with. `initialize`, `notifications/initialized`, `tools/list`,
`tools/call` and `ping` are implemented; anything else answers
`-32601`. A malformed line is answered with an error and the session continues.

`internal/mcp` hand-rolls this rather than taking the official Go SDK, which was
measured: it adds eight modules where the design allowed two. `docs/architecture/dependencies.md`
records the numbers.

## The terminal UI

`antler tui` is a keyboard-driven, full-screen browser over the same sources,
for a person at a keyboard: the issues, pull requests, wiki pages and builds
the organisation's roles fill, on a dashboard of tabs. It writes to pull
requests -- comments, approvals, edits, merges -- and creates an issue or
assigns one to you, each through the same confirmation gate as the `antler`
command it stands for; `--read-only` refuses every write before it starts.
`--fixtures DIR` answers every request from a directory of recorded responses
instead of the network, and refuses every write while it does. Its keymap,
views and configuration are in [docs/antler-tui.md](antler-tui.md).

**It refuses to start when stdin is not a terminal**, printing `antler tui needs a
terminal: stdin is not one.` and exiting non-zero rather than waiting for a
keystroke that will never arrive. That is what keeps `antler` unable to hang,
whoever or whatever runs it. Everything it shows is available as text from
another `antler` command, which is the form to reach for in a script, a pipe or
an agent.

## Design notes

- One binary, written in Go, with no runtime dependency; its behaviour is
  pinned by the suite and by the recorded server responses under
  `tests/fixtures/`.
- Read by default: writes to shared state are confined to the 28 commands
  above, all of which require confirmation. A token usually carries far more
  than these -- a Jira or Confluence Data Center personal access token, for
  one, has its account's own rights -- which is why the write surface is kept
  deliberately narrow.
- Credentials are read per call and sent as `Authorization: Bearer`. They live
  in an encrypted vault (`~/.config/antler/credentials.enc`, AES-256-GCM, mode
  0600) under a key held by the OS credential store, and are never written to
  disk in the clear, passed as a process argument, printed, logged, or read
  from the environment. `antler auth` writes them, and so does the `antler setup`
  wizard, which stores a typed token through the same code once its preview is
  confirmed.
- What else `antler` writes locally, none of which holds a credential:
  `seen.json`, timestamps and nothing else (see
  [Notifications](#notifications)); downloaded attachments under the system temp
  directory, only when `issue attachment-get` asks (see
  [Attachments](#attachments)); the Jira field-name cache, per source; a
  starter config for `config --init`; a profile fragment for `fields import`;
  and, for `context --init`, `.antler.json` plus a line appended to the exclude
  file git itself names for this working tree (`git rev-parse --git-path
  info/exclude`) -- `.git/info/exclude` for a plain clone, or, inside a
  worktree, `worktrees/<name>/info/exclude` under the **main clone's**
  gitdir, not something reachable by walking down from the worktree's own
  `.git` (a file, not a directory, in that case) -- never to the tracked
  `.gitignore`. `context --init` says so when it cannot find one, rather than
  claiming an exclusion it did not make. It writes at the repository root and
  refuses inside a linked worktree; `context --clear` removes it (see
  `docs/configuration.md`). `context --init` also records the clone it pinned
  in `pins.json` beside the seen file, so `./install.sh` can enable its
  organisation's skills there (and, pinned to a project, that project's own
  skill plugins), and `context --clear` forgets it -- also when
  the marker is already gone. Nothing else writes that file: resolving
  through a marker is a read and records nothing. A clone pinned before this
  release is recorded by running `antler context --init` there again; with
  the selection the marker already holds it needs no `--force` and leaves the
  marker untouched. `context --init --tracked`, allowed only for a
  `trace: tracked` organisation, writes the marker at mode 0644 and no
  exclude line, because that marker is meant to be committed; over a marker
  of the same selection it too leaves the file (and its mode) as it is
  unless `--force` is given. `antler context --list` shows the recorded clones under
  `pinned clones`, each re-read and re-resolved, and `--list --json` carries
  them as `markers` (`dir`, `file`, `for`, `project`, `organisation`, and
  `error` when one no longer resolves).
- `--json` returns a normalised model for the code-host and Jira reads and the
  server's own payload everywhere else; `--json-raw` returns the old output in
  both cases. See [JSON output](#json-output). The documents carry no
  version: a program depending on a shape checks `antler --version` against
  `CHANGELOG.md`, which names every shape change.
- Exit codes: `0` success, `1` error, `2` usage error, `3` host unreachable
  (the VPN is down, the network is, the name did not resolve, or a read's
  answer was lost),
  `130` interrupted. A write whose request was sent but whose answer never
  came back -- or came back `502`, `503` or `504` from a proxy -- is NOT `3`:
  it says it may have landed and exits `1`, because a script retrying on
  "unreachable" would otherwise post it twice. `antler whoami`
  reports an unreachable source on its own row, prints every other row, and
  then exits `3`; any other failed row makes it exit `1`.
- An unreachable host, or a web page where the API should be, ends with the
  first thing to check: `Is the VPN up?` for a Data Center deployment (and
  Jenkins) or a GitLab whose source is not `"public": true`;
  `Check your network connection, or the host's status page.` for Atlassian
  Cloud, github.com and a public GitLab such as gitlab.com.
