# Keeping the docs in sync

Moved out of `CLAUDE.md`, which keeps the checklist. This is the full reasoning.

A behaviour change usually needs updating in more than one place; they serve
different readers and drift silently:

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
| `CHANGELOG.md` | whoever reads `--json` with a program — **every `--json`/`--json-raw` shape change gets an entry** under "Unreleased", additive ones included, because a moved field fails silently (#221) |
| `.claude-plugin/*.json` | Claude Code itself — the plugin's identity, its version, what arms the write guard, and the MCP server it declares |

`.claude-plugin/plugin.json`'s `version` is `internal/version.Number`, not a
second number — `TestThePluginVersionIsTheToolchainVersion` fails the build when
they disagree, so a version bump means editing both. The hook configuration is
in `.claude-plugin/hooks.json` rather than `hooks/hooks.json` on purpose:
`install.sh` symlinks *every* file in `hooks/` into `~/.claude/hooks`, so a
`hooks.json` there would install as a hook named `hooks.json`. Keeping it beside
the other manifests is what lets `install.sh` stay free of its first exception.

**The skills are tiered, and the tiers are the rail.** `skills/antler/` is the
tool and **names no organisation** — which the boundary scanner now checks
rather than leaving to a grep somebody remembers to run: it walks every file
under `skills/` outside the organisation tier, against terms derived from every
confidential profile. It found the tool tier already handing out a shipped
organisation's Keychain service name. The organisation tier is `plugins/org-<name>/skills/`, whose
`org-<name>` skill is one organisation's facts: hosts, credential services,
project keys, repositories, and what must never reach a shared server. It is a
plugin of its own, enabled by `install.sh` at Claude Code's local scope in each
root of that organisation's projects and **never at user scope**, because a
skill in `~/.claude/skills` or a user-scope plugin loads in every repository on
the machine -- which is what the "Use ONLY in ..." descriptions used to be the
whole containment for (#167,
`docs/superpowers/specs/2026-09-26-org-skills-per-clone-design.md`).
`doctor.sh`'s "Organisation skills" section fails on either leak, and on a third:
a cached `antler` plugin copied before the move, which still ships
them as `antler:<name>`. Local scope is kept at a clone's MAIN
checkout, so `install.sh` resolves each root there (a subdirectory or a linked
worktree included), and `--no-skills` does not skip it -- that flag is the
plugin route's, and the one route that would otherwise never reach a clone.
Everything
between them — reviewing a pull request, responding to
review — is shared, because a process copied per organisation is a process that
drifts, and standardising it was the whole point.

Put a fact in the organisation tier and a method in the process tier. If a
process skill needs to know a host or a branch prefix, that is the signal it is
reaching for the wrong tier, not a reason to hardcode one.

`skills/antler/`'s description carries one more job: it tells an agent following
*another* skill to fetch through `antler` rather than an MCP. An Atlassian Cloud
MCP cannot see a Data Center server, and the generic process skills reach for
one by default — so without that sentence they fall back to asking the user to
paste a ticket `antler` could have fetched.

New **write** commands must be added to the enumerated write-command list in both
`SKILL.md` and `AGENTS.md`; agents are told those lists are exhaustive. A command
that writes only *local* state (`log watch`, `log unwatch`, `log --seen`,
`log ping`, `log unping`, `fields export -o`, `fields import`) goes in the
separate local-write list right below it —
keeping it out of the main table is what lets the `--yes` rule stay a single
unqualified sentence. Both lists are counted in prose ("Eight commands also
write..."), so adding one means fixing the number too. `pack add`, `pack update`
and `pack remove` are the one exception inside the local list: their write is
local, but `add` and `update` decide which hosts the person's tokens reach,
and `remove` takes away organisations every later command resolves against
(ruling 13), so they go through `write.Confirm` -- ask at a terminal, refuse
without one unless `--yes`. `setup add`, `setup edit`, `setup remove` and
`setup default` joined them for the same reason (each changes what every later
command resolves), and both files' local-write intro says "all but
seven" take no confirmation. An eighth gated local write means changing that sentence too.
**Neither list is hand-kept any more.**
`TestEveryWriteCommandIsNamedInTheAgentFacingFiles` and
`TestTheProseWriteCountsMatchTheRegistry` (`internal/cli/agent_docs_test.go`)
grade both files against `antler __write-commands`, which comes off the same
registry the command tree does — so a write command added without a row fails
the build instead of reaching an agent as a command it reads as a read. The
rule they enforce is one sentence: the command appears in backticks, spelled in
full, with or without the `antler ` prefix. The local count is the registry's plus
one, and the one is `log --seen` — a flag on a read command, so the registry
has no entry for it and never will.
Since the noun-verb regrouping (see "Command groups" below), a command named
here is the grouped form — the old flat name (`notif-watch`, `pr-approve`, and
so on) still resolves as a hidden alias, but is no longer what either file
advertises.

The committed completions come from `./bin/antler completion <shell>`, cobra's own
generator, rewritten by `python3 dev/gen-completions.py`. The script does not
list commands; it calls `antler __complete` when you press tab, so it describes
whatever tree the binary has. **Adding a command does not change it**, and it
cannot go stale. `doctor.sh` regenerates and diffs rather than comparing dates.

There were two generators until the Python TUI was deleted, and the reason is
worth keeping: `antler`'s completions were once generated from `bin/antler-py`'s
parser, on the reasoning that the two implementations were graded identical.
They stopped being identical at the cutover — `antler context`, `antler tui` and the
root `--for` flag are Go-only — so all three were uncompletable in every shell,
and the only check compared the files against `bin/antler-py`'s mtime, which was
never going to change again. `antler fields export` and `antler fields import` are
Go-only the same way, added later with no counterpart at all, and the reason
they needed no attention is the fix: the completions come from the binary's own
command tree, so a Go-only command is completable the moment it exists.
`TestOnlyAntlersOwnScriptsAreCommitted` is what stops a script for a deleted tool
sitting in `completions/` afterwards.

**The tool tier is a core and references.** `skills/antler/SKILL.md` is loaded
whole whenever the skill triggers, so it carries only what an agent needs on
every use: when to reach for `antler`, addressing, the write lists and their
counts, the write rule, the guardrails, and an index of
`skills/antler/references/*.md`. Each reference is one subject an agent opens
when the task is that subject, and its first line says when. It was one file of
some 14,000 words until the split, every one of them paid for on every trigger.
`AGENTS.md` mirrors the core rather than the whole skill and links the same
references by path, since any harness can read a file; it stays one file
(the skills-tiering design's D4). Four tests hold the shape:
`TestTheSkillsCoreIndexesEveryReferenceAndEachSaysWhenToReadIt` (the index and
the directory agree, and each reference opens with "Read this when"),
`TestAGENTSLinksEverySkillReference`,
`TestAGENTSMirrorsTheCoresSharedSectionsWordForWord` (the Addressing, Reading
and Guardrails sections are the core's, word for word, a reference's path
aside), and `TestBothAgentFilesGiveBothReasonsNeverToRunTheTUI`. The sections
that differ on purpose -- the core's Claude Code tools and write queue, the
mirror's confirmation rule for a harness without one -- are a reviewer's read. The installer copies the skill's whole directory, and
`doctor.sh` diffs it recursively, so a reference is installed and checked like
`SKILL.md`.

`SKILL.md` and `AGENTS.md` describe `antler`'s command surface, with one exception:
both tell agents **never to run `antler tui`**. That warning belongs there precisely
because an agent must not launch it — a TUI waits for keystrokes that never come
and hangs the agent until the process is killed. Since it can write, both files
also say the process left hanging is one that can change shared state,
not only one that never returns — a second, independent reason not to launch
it, layered onto the first rather than replacing it. Keep both reasons, in
both files.

