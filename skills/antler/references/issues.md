Read this when you read a ticket for a spec or a plan, fetch what is attached to it, or move, link, file or edit one.

# Issues

The commands are in references/commands.md; the write rules in SKILL.md,
"Write commands". What a GitLab or GitHub tracker refuses is in
references/hosts.md.

## Reading a ticket well

**Start narrow.** `antler issue <KEY>` first. Only pull `antler issue comments` when the
description is ambiguous or the ticket has been through review — but do check them
for anything non-trivial, since scope changes and UX decisions usually land in
comments rather than in the description; a decision to drop a field entirely can
exist *only* in a comment.

**Watch the output size.** Descriptions and wiki pages can run to tens of
thousands of characters. Use `--max-chars 1500` when you just need the gist, and
raise it only when you actually need the detail.

**Correlate rather than assume.** Ticket keys appear in branch names and commit
messages (`fix/PROJ-123-fix-lint`, `PROJ-123: resolve linting issues`), so
`git log --oneline | grep PROJ-123` is often the fastest way to find what already
shipped for a ticket before reading the ticket itself. `antler branches -f <KEY>`
does the same across repos, including branches never fetched locally.

**Jira descriptions are wiki markup**, not Markdown — `{code}` blocks, `!image.png!`
embeds, `*bold*`. `antler` lightly normalises these; inline images become
`[image: name]` placeholders. Under `--json` a description and a comment body are
the rendered text; `--json-raw` still has the markup.

**A `[image: name]` placeholder is fetchable.** When a ticket's meaning depends
on a screenshot or an attached log, do not guess and do not stop at saying so —
run `antler issue attachment-get <KEY> --all` and then `Read` the files it prints. PNG
and JPEG render; a `.log`, `.txt` or `.json` reads directly. Files land in
`antler-attachments-<uid>/<KEY>/` under the system temp directory, never in
the repo you are working in, and there is no flag to put them anywhere else.
Re-running fetches it again and replaces the earlier copy. Only if a
download genuinely fails, or the attachment is a format you cannot read (a
`.docx`, a `.zip`), say the meaning depends on something you could not see.
`issue attachments` and `issue attachment-get` are **reads**: no confirmation, no
`--dry-run`, never queued, and nothing on the server changes.

**"Assigned to me" resolves server-side** via JQL `currentUser()` on Jira, and
through each tracker's own assignee filter elsewhere. No username is hardcoded.

## When writing a spec from a ticket

1. `antler issue <KEY>` — requirements, type, components, linked issues.
2. `antler issue comments <KEY>` — scope changes, UX rulings, disagreements.
   `antler issue history <KEY>` when it matters who moved it where and when —
   who it was reassigned from, how often it bounced back to rework.
3. `antler cql "<feature>"` then `antler page <id>` — existing design docs, if any.
4. `git log --oneline | grep <KEY>` — what already shipped.
5. `antler pr <n>` / `antler pr diff <n>` — how a related change was actually implemented.

Distinguish what the ticket **states** from what you are **inferring**. `antler
issue` prints an `--- acceptance criteria ---` section; `(empty)` there means
the field exists and nobody filled it in. If acceptance criteria are absent —
common on Defect-type tickets, which often describe only a symptom — say so
explicitly instead of inventing them.

## Moving an issue through the workflow

`antler issue transition <KEY>` with **no target is read-only** — it prints the moves
available from the issue's current status and which fields each one requires
(`antler issue transitions <KEY>` says the same). Use it first; a project's workflow
is rarely the generic To Do/In Progress/Done, and what is possible depends on where
the issue currently sits.

Transitions can require fields, and `antler` checks before sending. On one
deployment, for example, `Fix Done` needs `description` and `customfield_10804`,
and `Won't Fix` needs a `resolution`. Supply them with `--field <id>=<value>` (or
`--resolution <name>`), and add `-c "..."` to attach a comment as part of the move.
You can name either the transition (`"Fix Done"`) or its destination status
(`"Blocked"`).

## Creating an issue

A Jira project may require **custom fields** on its create screen, so a bare
`--type X --summary Y` will be rejected *by `antler`, before any request*. On one
deployment, for example:

- `Task` / `Story` — `customfield_11100` (Committed): `Yes` or `No`
- `Defect` — `customfield_10804` (Product) and `--description`. Product is an
  issue picker that `issue fields` reports as `string`: it takes an issue **key**,
  and any other text is rejected with `No issue with key <text>`

Always run `antler issue fields --type <name>` first and supply what it lists via
`--field <name or id>=<value>` (a name is resolved against that screen; one two
fields share is refused). `issue fields --json` names, per field, whether it is an
`array` (so `--field` takes a comma-separated list) and, per allowed value, the
`key` the option must be sent under — that is the screen to read before building a
`--field` argument. `antler issue <KEY> --all-fields` lists every custom
field an issue already uses, by name and id. A field whose value is an object with
an id beside its name reads as the name under `--field` and `--all-fields`, and
`--json` carries the id beside it — `extraIds` under `--field`, `valueIds` under
`--all-fields`. Only an Advanced Roadmaps Team is written by that id; a version
or a component is written by its name, as it reads. Option fields are validated
against their allowed values locally, so a typo gives you the valid list instead of
a 400.

`--related-to <KEY>` (repeatable) links the new issue as it is filed. `--parent`
differs per tracker: on Jira it hangs the issue off an epic in the same write
(parent on Cloud, Epic Link on Data Center); on GitHub it files the issue, then
attaches it as a sub-issue (two writes); on GitLab it files a child Task in one
GraphQL write, written from GitLab's documentation and not yet measured live.

## Editing, attaching and linking

`antler issue edit` changes fields on a real ticket. `--labels a,b` replaces the
whole label list; `--add-label`/`--remove-label` do not.

`antler issue attach <KEY> <file>...` uploads files onto a ticket, 100 MB at most in
all. On Jira it is one request; on GitLab it is one upload per file, then a note
linking them that watchers are notified of (and `issue attachments` still lists
nothing afterwards); on GitHub it is refused. A file it sends is read when the
write is queued (references/writes.md, step 7).

`antler issue link A B` links two issues; **A is the outward side**, so `--type
Blocks` reads "A blocks B". `--types` lists the configured link types and writes
nothing; `--remove <KEY>` unlinks. A link between two organisations' issues is
refused — no tracker stores a link to another server's issue — so mention the other
issue in a comment instead. `issue link`, `issue vote` and `issue unvote` are
Jira-only.
