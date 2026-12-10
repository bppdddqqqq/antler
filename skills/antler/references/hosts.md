Read this when `antler context` shows a role filled by GitLab or GitHub rather than Jira and Bitbucket, or a command was refused by name on one host and you want what to reach for instead.

# What differs per host

`antler context` says which kind fills each role. A command a host cannot answer
is **refused by name**, before any request. That is the design: each would
otherwise return a plausible and wrong answer, which is why none of them is
approximated. Do not work around a refusal — read what it says and use what it
points at.

Which host can fill which role: Jira (Data Center or Cloud) the issues role;
Confluence (Data Center or Cloud) the wiki; Bitbucket Data Center the code role;
GitLab issues, code and wiki; GitHub issues and code, and the `ci` role as GitHub
Actions (a second `github` source); Jenkins the `ci` role. GitHub Enterprise Server
and Bitbucket Cloud are not supported: `antler setup` names them and stops.

## When the tracker or the wiki is GitLab

A GitLab source can fill `issues`, `code` and `wiki` at once, because a GitLab
project is the container for all three.

| What you wanted | Against GitLab | Reach for instead |
|---|---|---|
| `antler issue query "<JQL>"` | sent as **GLQL**, GitLab's own query language, verbatim; a query must name a `project` or `group` | `antler issue query 'project = "group/repo" AND state = opened'` -- the server's own error names what is wrong |
| `--sprint`, `--sort key/assignee/status` | refused by name | the sorts GitLab has are listed in the refusal (`updated`, `priority`, `summary`) |
| `antler issue link`, `antler issue vote`, `antler issue unvote` | refused: these are **Jira-only** | say it in a comment, or react in the web UI |
| `antler issue attachments` / `antler issue attachment-get` | refused: an upload is a project file linked from the description | read the description; the link is in it |
| `antler issue attach` | **works, as two writes**: each file is uploaded as a project file, then one new note links them | nothing -- but `antler issue attachments` still lists nothing afterwards; the links are in that note |
| `antler issue transition <ref> "In Review"` | refused, with the two real moves listed | `Close` or `Reopen` -- there is no workflow |
| `antler cql` | refused: no wiki search at all | `antler spaces`, then `antler page --title <title> --space <group>/<project>` |
| a custom field by name | *absent* -- not an error | there are none; do not retry with another spelling |

**A GitLab issue is `<group>/<project>#<iid>`.** An `iid` is per project, so a
bare `42` or `#42` works when exactly one project is configured and is refused when
more than one is, because guessing which project a number belongs to is how
somebody comments on the wrong issue.

**`antler issues` and `antler mine` work against GitLab.** They build their filter
in two forms and send the one the tracker can answer, so `--assignee`,
`--unassigned`, `--status`, `--project`, `--sort` and `-n` all work. The line
above the listing reads `filter: ...` rather than `jql: ...`, and names what
was actually sent.

**Two answers mean something different here than they look like.**

- An issue list can come back with **no total** -- `showing 20; the server did
  not say how many match`. GitLab stops counting past a threshold. That is not
  zero and not an error; do not report it as "20 issues".
- `antler issue comments` shows the **human** comments. GitLab's own notes
  endpoint is the activity stream ("changed the description", "added a
  label"), and those are filtered out. If a change you expect to see is
  missing from the comments, it may have been an activity entry rather than a
  comment.

**A disabled feature says so two ways.** `GitLab refused the wiki for <project>
(HTTP 403)` means the wiki is disabled **or** the credential cannot see it — the
server does not say which. `issues are disabled for <project>` is the certain one:
`antler` asked the project. Both mean tell the user to check the project's
settings; neither is something to retry.

**The seven GitLab issue writes work** — `create`, `edit`, `transition`,
`comment`, `assign`, `watch`, `unwatch` — and have been run against a real
project. `antler issue link`, `vote` and `unvote` are **Jira-only** and refuse
by name; so do `--field` and `--resolution`, which need a field screen GitLab
has not got. `issue create --parent` files a child Task through one GraphQL
write, written from GitLab's documentation and not yet measured live. The
wiki is read-only. The pull-request writes work against GitLab too: `pr edit`
sends `reviewer_ids` only when the reviewers change (it replaces the set), and
`pr merge --method merge|squash` sends nothing without the flag, so the project
decides (`merge` sends `squash: false`, which a project set to always squash may
override). `pr activity` is refused by name. A diff is read page by page up to
3,000 files (references/pull-requests.md).

## When the code host or the tracker is GitHub

- **Issues**: `antler issue query` sends GitHub's own search syntax, as written.
  `antler issues --sort` takes only `updated` and `created`. `issue create
  --parent <ref>` files the issue, then attaches it as a sub-issue — two writes.
  `issue attach` is refused; so are `issue link`, `vote` and `unvote` (Jira-only).
- **Pull requests**: `pr merge --method merge|squash|rebase`, where the default is
  the first method the repository allows, said in the confirmation. `mergeable=`
  reads `unknown` until GitHub has finished computing it, and `pr merge` refuses
  that as "try again shortly". Merging one pull request sends every other one
  into the same branch back there for some seconds (10-30 measured), so queue
  merges into one branch one at a time, never as one chain: the chain's second
  merge fails. No default reviewers are added and no groups exist:
  name people with `--reviewer`; `--reviewer-group` is refused by name. A reviewer
  filter (`--reviewing`, `--reviewer`) means a review still *requested*, and a
  filtered listing costs one search plus one read per row. `pr activity` is refused
  by name. A diff is read page by page up to 3,000 files.
- **CI**: GitHub Actions can fill the `ci` role (references/ci.md).
- **Rate limits**: an `HTTP 403` that names a delay is GitHub's secondary rate
  limit, treated like a 429 (references/troubleshooting.md).

## Bitbucket Data Center

- A draft is an `OPEN` PR with `draft: true`, filtered client-side; publishing one
  is a `pr edit --ready` (references/pull-requests.md).
- The whole-PR diff is served under a payload budget, and a capped diff says so
  (references/pull-requests.md, "The diff can be capped").
- `PUT /pull-requests/{id}` clears omitted reviewers, which is why `pr edit`
  re-sends them. Reviewer groups may only be applied by the web UI. A dead
  reviewer login fails the whole create.
- `pr merge --method` is refused by name. `comment edit` works only here.
  `pr activity` is a Bitbucket feed only.

## Atlassian Cloud

Jira and Confluence Cloud are read and written like Data Center, with an account
e-mail and an API token for the credential (references/setup.md). The one network
difference an agent sees is the unreachable-host message: on Atlassian Cloud,
github.com or gitlab.com it ends `Check your network connection, or the host's
status page.`, and no VPN is involved (references/troubleshooting.md).

## Jira boards (Data Center)

`antler board list --mine` lists the boards holding an open issue of yours, newest
first (or `--project KEY`); `antler board show <id>` prints columns and cards for the
active sprint, or a kanban board (`--mine` narrows it; Data Center has no quick
filters). Boards are read-only: no card is moved.
