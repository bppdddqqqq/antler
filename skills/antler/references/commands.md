Read this when you need the exact command line for a read or a write, a command's flags, what `--json` and `--json-raw` carry, which repositories a command acts on, or how the MCP read tools resolve.

# Commands

The command lines, which are also what each plugin tool runs: the reference
for what a command does. Where the plugin is loaded, call the tool rather than
the line (SKILL.md, "In Claude Code: tools first, the shell second").
`antler <command> --help` prints every flag of a command no tool serves.

**Commands are grouped under a noun**: `antler pr approve`, `antler issue create`,
`antler log watch`, `antler comment resolve`. Every older hyphenated flat name
(`pr-approve`, `issue-create`, `notif-watch`, `comment-resolve`, and 31 more)
**still resolves** -- it is a hidden alias, kept so that an instruction or a
script written against the old name keeps working -- but it no longer appears in
`--help` or completion, and running it prints one stderr line naming the grouped
form (`` antler: `pr-diff` is now `antler pr diff` ``). Use the grouped form; if you
see the old form somewhere (a saved note, a habit, another tool's output), it is
not wrong, just not what to reach for now.

```sh
antler whoami                      # check every credential; also prints the active configuration
antler whoami --json | jq -r '.rows[]|select(.role=="code").login'  # your login
antler config                      # show the effective config and where it lives
antler config --init               # write a starter ~/.config/antler/config.json
antler config set <key> <value>    # set one key in config.json, e.g. tui.refetchMinutes 15 (a write: only when asked)
antler config get <key>            # one key as config.json has it; `antler config` is the effective view

# Issues (Jira, and GitLab or GitHub where they fill the issues role)
antler mine                        # issues assigned to me, open only, newest first
antler mine --all                  # include Done/closed
antler mine --status "In Progress" # one status only
antler mine --project PROJ         # one project only
antler issue PROJ-123              # summary, status, links, subtasks, attachments,
                                   #   description, and acceptance criteria
antler issue PROJ-123 --field Product   # any other field, by name or id; repeatable
antler issue PROJ-123 --pr         # ids of the PRs whose branch or title names it
antler issue comments PROJ-123 -n 10    # on Jira the newest 10, oldest first; the header says how many older ones were left
antler issue history PROJ-123           # who assigned it, status moves, field edits; oldest first; `N of M` when the server cut it short
antler issue attachments PROJ-123       # what is attached: id, size, author, filename
antler issue attachment-get PROJ-123 --all          # download them, then Read the files
antler issue attachment-get PROJ-123 --name ui.png  # just one, by name or --id
antler issue query "project = PROJ AND status = Submitted ORDER BY updated DESC" -n 20
antler issue query "project = PROJ" --field "Story Points"   # a custom field per row, in one search
antler issue query                 # Jira default: open issues in the configured project
                                   # the query is the TRACKER's own language, sent as written:
                                   # JQL on Jira, GLQL on GitLab, search syntax on GitHub
                                   # (`antler jql` still works, as the old name)
antler issues                      # the configured project, recent first;
                                   # with none configured, every registered one
antler issues --sprint             # only the open sprint
antler issues --assignee <login>   # one person (a login, not a display name)
antler issues --sort priority      # updated|priority|key|summary|assignee|status (GitHub: updated|created only)

# Pull requests (acts on every remembered repo unless --repo is given)
antler pr list                     # open PRs, drafts excluded
antler pr list --state draft       # drafts only
antler pr list --state draft+open  # everything not yet merged or declined
antler pr list --state merged
antler pr list --state declined    # closed without merging
antler pr list --state closed      # merged + declined
antler pr list --state all
antler pr list --mine              # only PRs I authored (combines with --state)
antler pr list --repo repo-one     # one repo; repeatable
antler branches                    # branches per repo, newest commit first
antler branches -f CODE-1637       # substring filter on the branch name
antler repos                       # every repo in the project; * marks the remembered ones
antler reviewers                   # reviewer candidates: login state (live/dead) + config tags
antler users developer             # directory search; confirm a login before putting it on a PR
antler pr 823                      # + per-reviewer approval status and mergeability
antler pr 823 --issue              # the issue key its branch (else title) names
antler pr diff 823                 # changed files with +/- line counts
antler pr diff 823 --full          # the whole diff WITH code
antler pr diff 823 --file <path>   # one file's code + anchorable line numbers
antler pr comments 823             # comment threads, replies nested
antler pr comments 823 --unresolved
antler pr comments 823 --file <path>
antler pr activity 823             # every event oldest first: comments, replies, edits,
                                   #   verdicts, pushes, merges -- then a `cursor:` line
antler pr activity 823 --since <cursor>   # only what happened after the last run
antler pr commits 823              # the commits it would merge, oldest first on every host
antler pr checks 823               # CI checks on its head commit, from the code host; no ci role needed

# what changed since the user last looked, then what has stalled -- local bookkeeping, never the server
antler log                         # NEW/UPD across my issues, my PRs, and watched items,
                                   #   then a "waiting on others" / "waiting on you" tail
antler log --stale 4               # lower the waiting threshold for one run
antler log watch PROJ-456          # pin something; also <repo>/<pr-id> or a bare PR id
antler log unwatch PROJ-456
antler log ping repo-one/864       # record an out-of-band chase; drops the row from the report
antler log unping repo-one/864
                                   # do NOT run `antler log --seen` -- see SKILL.md, "Write commands"

# the list views badge their rows from the same marks: NEW = never opened,
# UPD = changed since the user read it, blank = seen. Reading a list marks
# nothing, so running these on the user's behalf is always safe.
antler pr list                     # badged
antler mine / antler issues / antler issue query # badged

# reads that pair with the writes below
antler issue transitions PROJ-123  # list the possible moves (a read; same as transition with no target)
antler issue fields --type Defect  # what a create needs
antler issue link --types          # the configured link types (a read)

# WRITES -- see SKILL.md, "Write commands", before using any of these
antler pr create [--from <branch>] [--to master] [-t "title"] [-d -] [--reviewer-group dev-all] [--draft]
antler pr create --reviewer-tag fe,qa [--reviewer <login>]          # tags, plus one-off people
antler pr edit 823 [-t "title"] [-d -] [--reviewer-group dev-all]   # fix a PR after the fact
antler pr edit 823 --remove-reviewer <login>                       # take a reviewer off
antler pr edit 823 --ready                                          # publish a draft (--draft reverses it)
antler pr approve 823
antler pr needs-work 823
antler pr unapprove 823
antler pr merge 823 [-m "msg"] [--method merge|squash|rebase]   # GitHub (default: the first the repo allows); GitLab: merge|squash (default: the project decides); refused by name on Bitbucket
antler pr decline 823 / antler pr reopen 823
antler pr comment 823 -m "text"                          # general
antler pr comment 823 -f <path> -l 56 -m "text"          # inline, on an ADDED line
antler pr comment 823 -f <path> -l 40 --line-to 47 -m "text"   # a range of lines
antler pr comment 823 --reply <commentId> -m "text"      # reply in a thread
antler comment resolve 823 <commentId> / antler comment unresolve 823 <commentId>
antler comment edit 823 <commentId> -m "fixed text" [--blocker|--normal]   # your own comment
antler pr watch 823 / antler pr unwatch 823

antler issue create --type Defect --summary "..." --field <id>=<value>
antler issue create --type Task --summary "..." --related-to PROJ-123   # repeatable
antler issue create --summary "..." --parent '#50'   # GitHub: files it, then attaches it as a sub-issue (two writes)
antler issue create --type Story --summary "..." --parent PROJ-12   # Jira: under an epic (parent on Cloud, Epic Link on DC; one write)
antler issue create --summary "..." --parent '#42'   # GitLab: a child Task, one GraphQL write (not yet measured live)
antler issue transition PROJ-123 "Fix Done" --field description="..."
antler issue comment PROJ-123 -m "text"
antler issue edit PROJ-123 -s "new summary" -d -        # -d - reads stdin
antler issue edit PROJ-123 --add-label regression       # --labels a,b REPLACES the list
antler issue link CODE-1743 CODE-1744                    # Relates (default)
antler issue link CODE-440 CODE-1745 --type Blocks       # A is outward: "440 blocks 1745"
antler issue link CODE-1743 --remove CODE-1744           # unlink
antler issue assign PROJ-123 --me | --to <user> | --none
antler issue watch PROJ-123 [--user <name>] / antler issue unwatch PROJ-123
antler issue vote PROJ-123 / antler issue unvote PROJ-123
antler issue attach PROJ-123 tm.log dump.zip            # Jira: one upload; GitLab: uploads + a note; not GitHub

# field-mapping profile -- never writes to the tracker
antler fields export                     # this deployment's custom-field name-to-id map, to stdout
antler fields export -o acme-fields.json   # LOCAL WRITE: to a file, for handing to another machine
antler fields import acme-fields.json      # LOCAL WRITE: install it here; --force replaces

# Wiki -- see references/wiki.md
antler spaces -n 50                # global; --type personal|all for more
antler cql "hierarchy tree" -n 20  # bare words become a text search; full CQL also accepted
antler page 1002801536             # by id
antler page --title "repo-one build" --space CODE

# CI -- see references/ci.md
antler ci jobs / ci builds / ci build / ci log / ci params

# Jira boards (Jira Data Center; read-only, no card is moved)
antler board list --mine           # boards holding an open issue of yours, newest first; or --project KEY
antler board show 12               # columns and cards (active sprint, or kanban); --mine (no quick filters on Data Center)
```

## Three verbs that read across every role

`antler status` is where things stand (your issues, your pull requests, reviews
waiting on you, anything watched) and never marks anything seen. `antler log` is
what changed since you last looked. `antler show <ref>` prints one entity of any
kind and adds no formatting of its own; it takes a ref, a ticket key or
`<repo>/<pr-id>`. `antler log` finds your issues in each tracker's own terms --
JQL on Jira, the assignee filter on GitLab and GitHub. All three are reads. A
`status` section that could not be read is printed as `could not be read: ...`
(an `error` key under `--json`) and the exit code is non-zero; a section that is
simply absent is a role this organisation does not fill.

## What changed, and what has stalled: `antler log`

"What changed / anything new?" is `antler log`, not `antler mine` plus
`antler pr list`. It reports only what moved since the user last looked, across
their issues, their PRs and anything watched, so it is both shorter and more
useful than two full lists.

`antler log`'s `waiting` tail measures quiet from the pull request's ACTIVITY --
its newest comment or verdict -- and not from the server's `updatedDate`, which
Bitbucket does not bump for either. `waiting on others` counts any actor's last
move; `waiting on you` counts the newest move that is not the user's own, so a
reply of theirs does not make their own question look answered. `--json` reports
that stamp as `activity` beside the server's `updated`.

`antler log ping <ref>` is safe to run when the user says they have chased
something out of band. It only silences that row's `waiting on others` line
until the PR moves; it can never silence `waiting on you`.

## Shared flags

Valid before or after the subcommand. `--json-raw` is refused (exit 2, naming
the flag) by `context`, `config`, `auth`, `profile`, `pack`, `setup`, `skill`,
`completion` and `mcp`, each with every verb under it: they read no server's
document and print no body. `--max-chars` is accepted there and changes nothing
(so an alias that always passes it keeps working). Their help offers neither, and
their MCP tools take neither `json_raw` nor `max_chars`.

- `--max-chars N` — truncate long bodies (default 6000; **`0` = no limit**). The cap is
  **per body**, and a cut is marked `... [+N chars]`, so that string is how you detect one.
- `--json` — JSON instead of formatted text. Always complete: it ignores
  `--max-chars` entirely. For the seven code-host reads — `pr`, `pr list`,
  `pr diff`, `pr comments`, `branches`, `repos`, `reviewers` — and for the
  issue-tracker reads — `issue`, `issue comments`, `issue attachments`, `issue query`,
  `issues`, `mine`, `issue fields`, `issue transition` with no target,
  `issue link --types`, and `issue history`, `pr commits` and `pr checks` —
  this is a **normalised model**, not the server's own payload: one shape per
  pull request, branch, diff, comment, issue or field screen. Everywhere else
  (`page`, `cql`, `spaces`, `log`, `config`) it is unchanged — the server's
  own payload for the wiki reads, `antler`'s own document for `log` and
  `config`. An issue's `description` and a comment's `body` come back as the
  **rendered text**, not the markup the server stores.
- `--json-raw` — what each of those printed before the model existed, exactly:
  the server's own payload, and where `antler` assembled a document out of several
  calls (`pr list`, `branches`, `pr comments`, `reviewers`) or read one array
  out of an envelope (`issue fields`, `issue transition`,
  `issue link --types`, `issue attachments`), that same document. Reach for it only when you need a
  field the model does not carry (`links` and most of `properties` on a pull
  request — `openTaskCount` and `mergeResult.outcome` are carried, as `openTasks`
  and `mergeOutcome` — a branch's build status, a repo's `id` and `description`,
  the activity envelope around a comment, a create screen's own `schema` object,
  a description's markup) — a field outside the model is absent, not renamed, so a key you
  cannot find under `--json` is the signal. It implies `--json`, so it is one
  flag, not two, and on every other command it prints the same thing `--json`
  does. It carries only what the command **asked the server for**: `issue <KEY>
  --json-raw` is a fixed field list plus each `--field`, so a custom field you did
  not name is **absent, not unset**. Name it with `--field <name or id>`, or read
  every field with `issue <KEY> --all-fields --json-raw`.

Avoid `--json` unless you need a field the formatted output omits — it is far
more verbose — and `--json-raw` only when `--json`'s model does not carry that
field at all.

## Remembered repos

Repo-scoped commands (`pr list`, `branches`, `repos`, `pr`, `pr diff`) read their
target from the configuration (the organisation's own list by default, or
`~/.config/antler/config.json`):

```json
{
  "jira":      { "project": "PROJ" },
  "bitbucket": { "project": "CODE", "repos": ["repo-one", "repo-two"] }
}
```

`antler pr list` and `antler branches` therefore cover **every remembered repo at
once** and group the output per repo. Narrow with `--repo <slug>` (repeatable) or
`--project <KEY>`. If the user asks about a repo that is not in that list, pass
`--repo` explicitly rather than editing their config — and use `antler repos` to
confirm the slug first.

## Over MCP

If this machine has the `antler` MCP server loaded — `.claude-plugin/mcp.json`
declares it, so installing the plugin gets it — its tools are the same reads,
generated from the same registry, and are the default way to fetch a ticket, a
pull request or a diff: the schema of each holds its arguments.

**Every tool there is a read.** No write is exposed by that server, because over
MCP there is no terminal for the confirmation gate to refuse against and the write
guard cannot apply. Do a write with the queue's own `mcp__antler__*` write tools
where the queue is on (references/writes.md), or by running `antler` in the
shell, so the user is asked. `antler_write_commands` lists what writes, if you
need to check. A flag that turns a read into a write (`--seen`, `--init`,
`--force`) is not offered over MCP either, and neither is `pr activity --follow`,
which never returns.

**A read tool answers for the session's starting directory, not yours.** The
server is started once, in the directory the session began in, and resolves
every call from there. Claude Code gives it no way to learn more: it reports
that same directory as the MCP roots and never updates it, after a `cd` or for
a subagent in its own worktree (measured). So when you work anywhere
else -- a subagent in another worktree or clone, or after a `cd` into another
project -- either pass `for: "<project or organisation>"` on every read tool
call, or run the read as `antler ...` in Bash, which resolves from the shell's
own directory. `antler context` in Bash says what your directory resolves to;
compare it with the session's before trusting a tool's default.

`antler tui` is not a tool, and must not be run from the shell either.
