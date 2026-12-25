# Rails: what the code guarantees, and why

Moved out of `CLAUDE.md`, which keeps a one-line index of these. Each rail is written as its reason, because the reason is the part that does not survive a refactor on its own. Section headings are unchanged, so a code comment pointing at "CLAUDE.md's <section>" finds it here.

## The name before antler

The tool was called `atl` until 2.23.0 renamed it to Antler, command `antler`.
Nothing reads the old name any more -- no variable (`ATL_<NAME>`, or the
installer's `DBT_<NAME>`), directory (`~/.config/atl`, `~/.local/state/atl`),
marker (`.atl.json`), OS credential store item (`atl-vault-key`), guard
program (`atl`, `atl-py`) or installer entry. The fallbacks went before the
first public release: nobody outside the team that used the old name ever had
an install under it, and every fallback was a second spelling each rail had to
hold. A file or program under the old name is somebody else's now, which
`pkg/config` and `internal/state`'s `oldname_test.go`,
`internal/secret`'s `TestAKeyUnderTheOldItemNameIsNotRead` and
`internal/guard`'s `TestOnlyAntlerIsAProgram` hold. The vault file's magic,
`atlvlt`, is the one place the old name survives, on purpose: it identifies
the format every vault already on disk is written in (`internal/secret/vault.go`).

The deleted Python files are named under `docs/` by the same rename as
everything else -- `bin/antler-py`, `bin/antler-tui` -- though they were gone
before it and never existed under those names.

## The rails, and where they live now

These were `bin/antler-py`'s architecture section for as long as Python was the
specification. The file is gone; **the rails outlived it**, and each one is now
a property of Go code. They are written as reasons rather than as a map, because
the reason is the part that does not survive a port on its own.

**There are three roles and three abstractions**, one adapter package per REST
contract under each: `pkg/forge` for `code` (`bitbucketv1`, `gitlabv4`),
`pkg/tracker` for `issues` (`jirav2`, `gitlabv4`), and `pkg/wiki` for
`wiki` (`confluencev1`, `gitlabv4`). `pkg/wiki` declares no writer,
because `antler` has no wiki write command and an interface with no implementation
is a claim nothing checks.

**`gitlab` is the first contract to fill all three**, since phase 6, and the
consequence is a property of GitLab rather than of this code: a GitLab project
is the container for issues, code and the wiki at once, so the three roles
address the **same `repos` list**, read once by `client.Projects` and handed
to a constructor through `client.Deps` (`Opener.Deps`; `internal/cli`'s
`adapterDeps` embeds it and adds the CI-only fields). There is no per-role configuration key
and there must not be one — settings are keyed by KIND, which is what makes one
lookup answer for all three. The three `pkg/*/gitlabv4` packages stay
separate for the reason the abstractions are separate: they implement different
interfaces over different endpoints and share a hostname, not a contract.

**Selection is one contract table, in `pkg/client/contract.go`.** It replaced
`kindServesRole` plus a `switch s.Kind` inside each of `newCode`, `newIssues`
and `newWiki` (now `Opener.Code`, `Opener.Issues` and `Opener.Wiki` in
`pkg/client`) — and a fourth, selecting the writing half in
`codeWriterWithGate`, which the design that planned this work had not counted.
`client.ServesRole(id, role)` is the single predicate (`internal/cli`'s
`contractServesRole` wraps it only to answer `RoleCI`, whose rows stay
there). A **nil constructor** is
the empty cell's spelling and carries the weight the old empty cell did:
GitLab's issues and wiki must answer false *by name* until phase 6, never panic,
and `TestEveryRoleHasAnAdapterOrRefusesByName` walks every contract × role cell
to make a forgotten constructor fail the build rather than reach a user as a nil
dereference. `internal/cli/roles.go` imports no adapter package at all, which is what makes
the table the single place selection happens rather than merely the main one.

**An adapter is named for the contract; the version axis is the PRODUCT
RELEASE, not the REST path.** The earlier rail said the REST path version is
what differs. Bitbucket disproves it: its published specification carries **368
paths and not one `1.0`** — every versioned segment is the literal string
`latest`, which by construction distinguishes nothing, so `bitbucketv1` is named
after the one field in the document carrying no information. The field that does
carry it is `info.version`, naming the release: `10.4`, `11.2.1`.

So a contract id is `<product>-<deployment>-<baseline>` — `jira-dc-11`,
`jira-cloud` — and `Source` carries `Contract`, which selects the adapter, beside
`Version`, which **drives nothing**. Behaviour comes from the declaration, truth
from the probe, and disagreement is reported by `doctor.sh` rather than branched
on: a version steering a request path would be behaviour no offline test could
grade, and `go test ./...` running with no network is not negotiable.

Packages are **not** renamed to match contract ids, because one package can
implement several: `jirav2` serves both `jira-dc-11` and `jira-cloud`, Cloud
having turned out to serve `/rest/api/2` and return descriptions as plain
strings. A new baseline that is wire-compatible is then an id appended to a list
rather than a package; one that is not earns its own, which is the case a
versioned name was honest about all along.

`Source.Kind` stays `jira`/`bitbucket`/`confluence`/`gitlab` and is untouched by
any of this, for the reason it always was: `roles.go:settingSection` returns it
as the effective-config section name, so a kind of `jira-cloud` would file a
Cloud organisation's field overrides under a section nothing reads — a wrong
answer with no error.

- **A code host's capability is declared on the READ interface, and the
  reviewer filter is TWO capabilities rather than one.** `forge.Capabilities`
  carries `Verdicts`/`Records` and `Features`/`Can` side by side, and
  `Capabilities()` is a `forge.Code` method rather than a `CodeWriter` one --
  matching `tracker.Issues` and `wiki.Wiki`, and because the first caller that
  needs it is a read: `internal/cli`'s `planSections` answers "may this section
  ask?" before `antler tui` starts and holds a `Code`. `FeatureReviewerByLogin`
  and `FeatureReviewerMine` are separate because a host can identify an account
  by an opaque id and not by a login -- the same split `tracker`'s
  `FeatureAssigneeByLogin` already makes -- so one capability would be a false
  refusal on one host or a false promise on another. The typed
  `ReviewerFilterUnsupportedError` stays beside them for the caller that asks
  by doing, and `TestEveryCodeAdapterDecidesAboutTheReviewerFilter` walks the
  contract table so the declaration and the refusal cannot drift.
- **A section the USER wrote is refused; a tab the board DERIVED is dropped.**
  Both happen at load, before the TUI starts. Refusing a derived tab would make
  `antler tui` unusable on a host that lacks a capability, for a tab nobody
  asked for by name, which is worse than the empty tab the load-time check
  exists to prevent -- so a derived tab the organisation cannot answer is left
  off with a note (`derivedDroppedNote`, a `Dropped` entry on the tab row and
  under `?`), and `planSections` (`internal/cli/tui_sections.go`) lets it
  through unplanned, since the derivation already asked every question
  planning would. A written section is every layer the board can come from --
  the person's `projects.<name>.tui`, the project config's `tui`, their global
  `tui` -- because each of those is a list somebody wrote down. There is no
  shipped list any more (the Mine, Review and Assigned to me stand-ins were
  retired with `config.DefaultSections`; `Config.Sections` is the declared list
  alone), and the Overview is not a section anyone can write: its role is
  declared in `internal/tui` and `ValidateSections` refuses it as unknown. A
  refusal from one of the two project layers
  ends with the layer it came from (`config.WithBoardOrigin`), because the
  person reading it may not be the person who wrote it, and `antler config
  set` words the same refusal through the same function.
- **`antler status` never writes state, and that is why it needs no isatty gate.**
  The gate exists to stop an agent consuming a change list its human has not
  read; a command that writes nothing cannot. `status` badges from the marks
  through `state.Badges`, which reads, and never calls `state.MarkSeen`. The
  test asserts the state file's BYTES rather than the absence of a call,
  because the absence of a call is what a later edit puts back.
- **An entity is named by a ref, and a ref names its SOURCE.** `internal/ref`
  is the grammar — `<source>:<local>` — and it imports nothing, which is what
  lets `internal/state` migrate a key without reaching for the profile layer.
  The prefix is the source's name and never its kind: a kind cannot say which
  server answered, so an organisation with two Jiras would have two tickets
  wearing one key. `#` and `!` are the only separators that cannot occur in a
  repo path, which is why a path may hold any number of slashes — the
  `strings.Split(ident, "/")` expecting three parts that preceded them was
  ambiguous against a GitLab path, not merely Bitbucket-shaped.
- **A login is never a map key on its own.** `forge.User.Name` is source-local
  and the type carries `Source` beside it, because two servers can each have an
  "a.developer" and they are not the same person (#45). `tracker.User` has no login
  at all, Cloud having none. The one map keyed on a bare login is safe because
  every user in it came from one call against one source, and it says so.
- **A bare key never reaches a non-primary organisation, and `Env.route` is
  the one place a key chooses its organisation.** A project config may bind
  further organisations under `also` (schema 3.3); the primary answers every
  unqualified command and takes every write, and the rest are read-only
  unless named. `route` (`internal/cli/route.go`) runs before a command's
  `RunE` and hands it the `Env` of the organisation its key belongs to: a
  ref goes to the bound organisation using its source in that role, primary
  first, and a ref naming a source nobody binds is refused -- in a
  one-organisation setup too, because `show` and `log` used to read such a
  ref's id from the ACTING source whatever its prefix said. A bare key goes
  to the primary unless another organisation also claims it, or only another
  does; then it is refused, listing the candidate refs. Routing it to the
  one other claimant would make a write reach a server nobody named, which
  is the one mistake the design exists to prevent.

  **A claim is grammar plus configuration and never a request**
  (`internal/cli/claims.go`): a Jira's `issueKeyPrefixes` or `project`, a
  GitLab or GitHub tracker's `repos`, a code host's `--repo` -- or, without
  one, the checkout's `origin`, which is local git configuration and not a
  request (`TestTheCheckoutsOriginPlacesABarePullRequestId`). A claim that
  asked a server would spend a credential and the host's budget to decide
  whether to refuse, and would make the refusal depend on the VPN; the exit
  test pins it with a store that fails the test when asked for a credential
  (`TestExitABareKeyInATwoTrackerProjectIsRefusedNamingBothRefs`). With one
  bound organisation, or a run `--for` narrowed, there is no claim check at
  all, which is what keeps every existing setup's output byte-identical.

  **Each command declares the role its key belongs to** on its `Spec`
  (`Keys []KeyArg`), and `TestEveryCommandTakingAKeyDeclaresItsRole` walks
  the registry so a new command cannot skip the step -- for a positional
  named `key`, `OTHER-KEY`, `id` or `ref`, which is what that test can see;
  a key taken as a flag (`issue create --parent`) is not routed. **A write
  that leaves the primary says so at the gate**: `write.Gate`
  carries a `Target`, `Confirm` prints `target: organisation <o> (source <s>
  at <host>), ...` before it asks, and `Env.gate` fills it only when the
  acting organisation is not the primary, so no existing prompt or
  `--dry-run` line changed (`TestAWriteToAnotherBoundOrganisationNamesItsHostBeforeSending`).
- **A SOURCE is where work is done; an ORGANISATION is who it is provided
  from.** This is the distinction the config model rests on, and it is not
  ownership — which is how the original design phrased it and why the two were
  confusable.

  A source is infrastructure: a GitLab, a Bitbucket, a Jira, with its own
  management and credentials, and it is *where a job is actually carried out*.
  An organisation compounds sources into the thing that takes a product
  end-to-end, and names the party the work is **provided from**.

  **The same company can be both, and one shipped profile is.** Its company is
  a source — it runs its own GitLab and Atlassian Cloud, which facilitate
  development — and an organisation, because it takes in-house projects
  end-to-end. Those are two different facts about one name, and conflating
  them is what makes a question like "what is that company's Jira project?"
  look answerable when it is not.

  **The consequence is where a project key belongs.** An organisation that
  compounds several internal projects has no single one, so the key is a
  property of a `project` entry rather than an organisation default.
  The shipped Data Center organisation gets away with an organisation-level
  default because that engagement is effectively one project; the shipped
  GitLab-and-Cloud organisation deliberately has none, so a listing there has
  to name its project with `--project`. Adding an organisation-level
  default for an organisation with many projects would make every unqualified
  listing quietly answer about one of them.

  **A listing with no project refuses by name** (`noProjectErr`, #83), the way
  the code role's `bbProject` (`internal/cli/bitbucket.go:58`) always has. It
  used to interpolate the empty string and let the server answer about a
  `project = ` syntax error instead. The refusal sits where the JQL form is
  CHOSEN rather than inside `jiraProject`, because an empty answer is
  legitimate there: a GitLab role with several repos returns one deliberately
  and lets its own adapter refuse in that role's vocabulary. `mine` is exempt
  -- `mineJQL` adds the clause only when there is a project, so it has never
  needed one.

  **`extends` composes ORGANISATIONS, never sources** (schema 3.2). A child
  inherits its parent's roles per role, its defaults section by section and
  key by key (one level deep: a map value such as `jira.fields` is replaced
  whole), its overlays and its `org-<parent>` plugin -- and never its
  projects, for the reason above: a child does not answer for the parent's
  projects. What crosses is source NAMES. An `extends` declares no host and
  no credential key, so it cannot create the two-hosts-one-key case the
  credential rule refuses; the pack gate's `reaches` block shows every
  outside source a pack's organisations would send a token to, inherited or
  named directly.

  **`trace` is never inherited, and is strictest along the chain.** An
  organisation reads `tracked` only when it declares it AND every ancestor
  does (`Catalog.TraceOf`). Inheriting it would make a child tracked because
  its parent is; reading the child alone would let it escape its parent's
  `none` -- but the parent's roles are the parent's servers, so a child of a
  client organisation works in that client's repositories, and a committed
  marker there is the leak the rail exists for. Relaxing it needs a
  declaration in every profile along the chain.

  **A broken chain refuses its own organisations, not the configuration.** A
  parent nothing declares (absent, an overlay, a skipped pack's claim), a
  cycle, or more than `maxExtendsDepth` (4) ancestors is one `Clashes` line
  per root cause at every load, and `Catalog.Resolvable` refuses that
  organisation and every descendant by name wherever it is selected. Making
  it fatal would stop every command on the machine for one team's profile --
  or for one pack removal -- against the precedent that a pack which does not
  load is skipped rather than fatal. At install (`profile import`, `pack
  add`, `pack update`) it IS a refusal, the same split as the credential rule.
  The two that change ANOTHER organisation's chain answer differently because
  one asks and one does not: the pack gate WARNS before its question, naming
  every outside organisation an add, update or remove moves, revives or
  orphans; `profile import --force` and `profile remove` ask nothing, so they
  REFUSE to orphan one (`orphansOf`, `internal/cli/profile.go`) -- a write
  that cannot say it first must not do it silently.

  `applyLayers` walks `Catalog.Layers` -- the organisation, then each
  ancestor -- and an organisation with no lineage is a chain of one, so
  `antler config` stays byte-exact for every setup that extends nothing
  (`config_backcompat_test.go`, `tests/fixtures/org-<organisation>/config/`).

- **An organisation's own pack decides what loads in its clones.** A
  project's roots are where `install.sh` enables its primary's
  `org-<organisation>` plugin, and a pack reached the machine through the
  gate, which listed only its OWN plugins and organisations. So a pack's
  project may name as primary only an organisation that pack declares --
  a `projects/*.json`'s `primary` and a profile `projects` block's
  `organisation` alike: `pack add`/`pack update` refuse any other at the
  gate (`checkProjectConfigs`), and a copy installed before that rule is set
  aside where it is read (`Catalog.addProjectConfigs` for the file,
  `BuildCatalog` for the block) with a warning, so `context --list --json`
  lists no roots for it as a project -- only under `setAside`
  (`Catalog.SetAside`), where both scripts look for the plugin an install
  from before the rule enabled: said as `setaside`, and removed by
  `install.sh --uninstall` alone, since a normal run never removes a plugin.
  Under `also` another pack's organisation is still
  allowed -- that is a read, said by the gate -- but its plugins and its
  ancestors' are never enabled there: `projects[].alsoEnabled` leaves it out,
  and the scripts read that answer instead of `also` rather than working it
  out. A project skill follows the same rule (`projectSkills`): only from the
  pack that defines the project and declares its primary, or for the
  person's own project config.

  **What this closes, and what it does not need to.** Those are the routes
  through a pack's project naming another pack's organisation directly -- as
  a project config's primary or `also`, or as a block's organisation. The
  fourth route, **`extends` lineage**, is closed by consent rather than by
  refusal: a pack's own organisation may extend another pack's (Phase 4's
  team pack extending a company pack is the layout it exists for), and
  `install.sh` enables each ancestor's `org-<parent>` in every clone of the
  child, from `organisations[].lineage` -- so the gate names it. For every
  project the pack ships, `pack add` and `pack update` print
  `project <p> enables org-<parent> from pack <other> in <roots>  (through
  <child> extends <parent>)` for each ancestor plugin another installed pack
  ships (`pack.Contents.Crossings`, computed in `lineage`), and an update
  diffs it as `+`/`-  enables`. An ancestor NO pack declares -- the person's
  profiles, where `install.sh` imports a checkout's confidential ones, or
  `$ANTLER_PROFILE_PATH` -- is named too, as `from your profiles` or `from
  $ANTLER_PROFILE_PATH`, `wherever ./install.sh finds that plugin in its
  checkout`: an organisation no pack declares is the ONLY one whose plugin
  is the checkout's `plugins/org-<o>` (`organisations[].plugin` is
  `"checkout"`), which antler cannot see, so it is named whatever the
  checkout ships, erring toward saying more. An organisation a pack declares
  never gets the checkout's: its plugin is its pack's or none (`orgPlugin`
  over `Catalog.DeclaringPack`, any pack declaring it rather than only the
  winning declaration), and the scripts read that answer instead of falling
  back by name. Those two halves together are why a pack cannot aim the
  checkout's own organisation plugin at roots it chose with the gate saying
  nothing: extending one no pack declares is named at the gate, and
  re-declaring that name itself, or extending a pack's organisation that
  ships no plugin, loads nothing at all (final fix wave I1 -- fix round 1
  had closed only the first, while the scripts' old `market_for` still fell
  back for the other two). It is a line of the summary the person's
  yes approves, not a prompt of its own. `doctor.sh` says the same fact as an
  `info` line per clone, read from `organisations[].crossPack` (`pack` empty
  and `source` naming where for a non-pack ancestor, said only where this
  checkout ships the plugin), never worked out from the lineage itself;
  nothing records the yes, so it never warns. A binding's `will not enable`
  sentence leaves out a plugin a crossing line enables, rather than
  contradicting it.
  Project skills are not reached that way: `projectSkills` asks for the
  primary's own pack.

- **A command addresses a role, never a host.** `HOSTS` was a three-entry map
  from `jira`/`bitbucket`/`confluence` to a hostname and a Keychain service.
  `pkg/config`'s sources, organisations and roles replaced it, which is
  what let a fourth kind and a second organisation exist at all. Nothing
  downstream of resolution should know a hostname.
- **Config precedence is CLI flag > user config > profile, refined by SCOPE.**
  Read it through the effective-config accessors, not by reaching for a section
  directly. The refinement: a layer that names the thing it applies to -- a
  project, a `.antler.json` marker -- beats a bare section in the user's
  config, which names nothing. Among the scoped layers the narrowest lands
  last: the project's own settings (whichever file defined it), then the
  user's `config.json` `projects.<name>.settings`, then the marker
  (`Config.applyLayers`). Resolution's rule 3 is the nearest `.antler.json`
  **or `.antler/project.json`**, the marker winning in one directory. `Effective.mergeOver` is that half and
  `mergeUnder` the other; `applyLayers` splits them. Without it a global
  `jira.project` outranked a projects entry declaring one, so the remedy this
  file documents for an organisation with several projects did nothing, and a
  listing resolved under another organisation answered about a project that
  server had never heard of. Only the keys a scoped layer DECLARES are
  overridden -- the rest still come from the user's file.
  `roles.go:settingSection` returns `Source.Kind` as the section name, which is
  why a Cloud source is `{kind: "jira", contract: "jira-cloud"}` and not
  `kind: "jira-cloud"` — a different kind would file the same product's
  settings under a section nothing reads.
- **A project config committed to a repository is untrusted input.** It
  arrives with whatever was cloned, so `pkg/config/repoproject.go` reads
  and parses `.antler/project.json` (the first two checks below),
  `Catalog.checkRepoProject` holds it to what is installed (the next three)
  and `Catalog.checkPlacement` to where the person placed the clone (the
  last), before anything uses it, each check closing a specific way a clone
  could steer this machine:
  - **No symlink, regular file only, at most 1 MiB, opened without following
    or blocking.** Git commits a symlink as readily as a file, so
    `.antler -> ~/.ssh` or a link to another project's config would be read
    as the clone's own; a FIFO would hang every command run in the clone.
  - **One parser, forbidden keys refused anywhere, in any case, at any
    minor.** `sources`, `host(s)`, `credentialKey`, `contract` and `trace`
    are what decide which server gets which token and whether the toolchain
    may leave a trace; a cloned file naming an installed credential key at
    a host of its own would otherwise have that token delivered there. The walk is
    case-insensitive because the decoder is, and runs before the higher-minor
    leniency so `"schema": "3.9"` cannot turn a refusal into a warning.
  - **Only an installed organisation.** A clone cannot bring an
    organisation of its own, so every host it can reach is one this machine
    already chose.
  - **A known project keeps its organisation.** Otherwise a clone could
    move a known project's writes to another installed organisation's server.
  - **Every bound organisation is `trace: tracked`.** Under `none` the file
    is itself the leak, and is refused with the remedy (`git rm -r .antler`).
  - **It may not move a directory the person placed** -- by `roots`, or by a
    marker git does NOT track above it (or outside any repository). A
    committed marker is clone content and vouches for nothing; git calls go
    through the hardened helper in `pkg/config/git.go` (scrubbed
    `GIT_*`, pathspec variables included, no fsmonitor, no prompt), because
    an inherited variable was enough to make a committed marker read as the
    person's. A committed `.antler.json` that rule 3 picks is held to the
    same judgement (`Catalog.checkMarkerPlacement`): it came with the clone
    exactly as the file did, and was the way round it.
  - **A marker is read the same way** (`ReadMarkerAt`): no symlink, regular
    file only, at most 64 KiB, opened without following or blocking. A
    committed `.antler.json -> /dev/zero` read every command in the clone,
    MCP tools included, out of memory.

  A refused file is a resolution error where it would be used and a warning
  where another selection wins -- never silently replaced by a central copy,
  which would let a clone's broken file change which definition answers
  without a word. It never enters the catalog either, so `context --list`
  and `install.sh` are the same inside a clone as outside it.
- **A credential is fetched per call and never stored in the clear.** `get_pat`
  shelled out to `/usr/bin/security`; `internal/secret` is now a vault --
  AES-256-GCM over `~/.config/antler/credentials.enc`, mode 0600, under a 32-byte
  key that is the ONE item the OS credential store holds for this tool. The
  rail is unchanged and is the strictest one here: never written to disk in
  plaintext, never passed as a process argument, never printed, never logged,
  and **no environment-variable fallback**.
  - **`antler context --export <file>` is the one exception, and a deliberate
    one.** It writes what `antler context` shows -- every organisation the
    project binds, with their repositories and tokens -- to a file another device opens (`pkg/transfer`), unencrypted: a
    transfer should need nothing typed on the other side, and keeping the file
    safe on the way is the person's to do. It refuses without a terminal, so an
    agent cannot turn the vault into a file it can read; it creates the file at
    0600 and never replaces one; it takes no token the project does not use,
    prints none, and says in its output that the file is not encrypted
    (`TestContextExportNeverWritesWithoutAPersonATokenOrANewFile`). `auth
    export` stays the encrypted copy of the whole vault.
  - **There is no `--token` flag on any `antler auth` verb, and there will not
    be.** `add` and `setup` prompt with echo off and refuse when stdin is not
    a terminal, which is why an agent cannot supply a credential at all.
  - **On macOS the write path is a pseudo-terminal**, because `security(1)`
    takes a password as a flag (argv, forbidden) or at its own prompt, and
    piping to it was measured and silently stores an EMPTY password. That is
    the hand-written `unsafe.Pointer` ioctl the dependency table declined for
    wincred, taken deliberately: the alternative was the master key in argv,
    and that key unlocks every credential the vault holds.
  - **A read falls back to the pre-vault per-source item and never writes it
    back.** That is what lets the vault land without stranding an install
    that has not migrated; the copy is `antler auth migrate`, which the user
    runs. `internal/secret/legacy.go` is the transitional half and exists to
    be deleted.
  - **`$ANTLER_PROFILE_PATH` cannot move a credential, or place another
    organisation's project.** A document on it that claims a key an earlier
    profile or pack uses at another host is not read (`config.pathDocs`): a
    cloned repository's `.claude/settings.json` `env` can set the variable.
    Its `projects` block may name only organisations that document itself
    declares and no document read before it declares, or the whole block is
    refused with a warning naming it (`foreignPathBlock`): a project's roots
    are where `install.sh` enables its organisation's plugin, so without it
    the environment could aim a pack's confidential `org-<o>` at roots of its
    own -- by naming the pack's organisation, or by re-declaring its name
    (reusing the pack's own source, so no credential moves) and naming that.
    `pathDocs` refuses a document; what stops the token is the binding below,
    which also covers what `pathDocs` cannot see.
  - **A credential is sent only to the host it was stored for (#289).**
    `$ANTLER_CONFIG`, `$XDG_CONFIG_HOME` (which moves the whole directory the
    person's profiles and packs are read from, the pre-rename fallback
    included) and `$ANTLER_PROFILE_PATH` are environment of the class above,
    and a vault key no loaded profile claims -- one left by `profile remove` or
    `pack remove` -- was free for any of them to claim at any host. Refusing
    documents one route at a time left the next one open, so the fact moved to
    where the environment cannot reach: the vault records each credential's
    origin (`https://` and the host, lowercased; `transport.Origin`) beside the
    secret, under the same AES-256-GCM. `auth add` and `auth setup` record the
    host their prompt named. The check has two walls, in two packages, because
    the first is a desktop fact and the second must hold for any caller:
    - **`transport.New` is the wall that holds for every store.** It is the
      one constructor every request with a credential passes. It asks its
      `SecretStore` for the credential under the key FOR
      `Origin(target.Host)`, and refuses -- before building the client, so
      before anything is sent -- any answer whose `Host` is not that origin.
      An empty `Host` is refused too, and so is a target with no host (whose
      origin is `""`, which an unbound credential's empty `Host` would
      otherwise match). Its words are `pkg/`'s own, name no `antler`
      command, and never format the token. It checks the answer itself
      rather than trusting the store because a store a caller wrote never
      judges: it would send whatever it returned wherever the target points.
    - **`internal/secret.Credentials(store)` is the command line's
      `SecretStore`, and it is where the vault's judgement lives.** It calls
      the store's `Get`, then `checkOrigin` -- `CheckHost`'s comparison, on an
      origin `transport.New` already normalised, with no second
      normalisation because `Origin` is not idempotent on every host. That
      refuses a recorded host that differs, in words that name `antler auth
      add`, or lets the vault judge an unbound credential and bind it. Then
      it returns a copy stamped with that origin as its `Host`. On this path
      `transport.New`'s own check never fires: it is the second wall, not the
      first. `CheckHost` stays in `internal/secret` and is not exported from
      `pkg/`, because its unbound rule (the configuration under the account's
      own home vouches for it) reads the user database, which means nothing
      on a phone, and a library that quietly accepted unbound credentials
      would recreate the hole #289 closed.
    - **The migration rule.** A credential with no recorded host -- every
      legacy per-source item, every entry an older build wrote -- is sent to a
      host only when `config.TrustedCredentialHosts` gives its key that host:
      the profiles and packs (a skipped pack's claims included) under the
      account's own config directory, with `$ANTLER_CONFIG`,
      `$XDG_CONFIG_HOME`, `$ANTLER_PROFILE_PATH` *and `$HOME`* ignored -- the
      home directory is the one the user database names, `$HOME` only where
      that lookup fails. `config.json` is not read: it declares no source a
      request goes through. A vault entry is then bound there by that use
      (bookkeeping: a failed bind never fails the read); a legacy item is
      judged the same way on every use and never written, because copying it
      is `auth migrate`'s. Anything else is refused, telling the person to
      re-run `antler auth setup`, which asks again for exactly the stored
      unbound credentials their source's host could not use. One bound to
      another host it leaves alone without `--force`, naming both hosts:
      the host it would bind to comes from the configuration loaded now,
      which the environment may have redirected, so offering the prompt
      there is how a typed token would be rebound to the redirected host.
      Rebinding takes `auth setup --force` or `auth add`. An ordinary install's
      configuration IS the trusted one, so it binds silently on first use;
      a person who sets `$XDG_CONFIG_HOME` for everything runs `auth setup`
      once.
    - `auth migrate` binds a copied item only where the trusted configuration
      vouches for its host: nobody typed that token, so the loaded
      configuration is no reason to aim it anywhere.
    - A store that cannot judge an unbound credential (the `Fake`, a caller's
      own `Getter`) is not refused by `checkOrigin`: the credential passes,
      `Credentials` stamps it with the origin it was asked for, and
      `transport.New` then accepts it. **That route is open on purpose** --
      it is what keeps `secret.Fake` and the test stores built on it working
      -- and what keeps production off it is tests, not types:
      `TestTheStoreEveryCommandOpensJudgesUnbound` (`secret.Open`'s store
      judges), `TestTheCLIsStoreJudges` (the production `openStore` does),
      `TestTheStoreEveryCommandGetsJudges` (so does the store on the `Env`
      every command runs with, which a wrapper added in `newEnv` would
      otherwise defeat) and `TestEveryClientIsBuiltThroughTheCLIsCredentialPath`
      (a `transport.New` or `client.Dial` anywhere in `internal/` or `cmd/`
      except `newClient` in `internal/cli/client.go` fails the build). Delete
      one and nothing else notices; a bound credential is held to its host
      whichever store hands it over.
    - Binding writes the vault on a read path, so every read-modify-write of
      the vault -- `Put`, `Delete`, `Import`, a bind -- holds the process's
      mutex and an advisory `flock` on `credentials.enc.lock` beside it
      (in-process only where there is no `flock`), and each save goes through
      a uniquely named `.tmp` sibling: one fixed name let a second writer
      truncate the first's file between its write and its rename. Without the
      lock, a bind in a long-running TUI could re-save a vault read before
      `antler auth add` stored a credential in another terminal, and drop it.
      A bind waits 200ms for the lock and otherwise gives up (it is redone on
      the next use); a write the person ran waits 5s. A bind also never
      overwrites an entry whose token changed since it was judged.
    - An older build still on PATH reads a bound vault (the field is additive)
      but drops every recorded host when it next writes the vault. That
      degrades to the migration rule, never to an unchecked send.
  - **Known gap (B6): what else a repository's settings can set.** A cloned
    repository's `.claude/settings.json` `env` reaches every command an agent
    runs in it, and the entries above close only the routes that move a
    credential or place a project. Three more variables reach antler the same
    way, and none of them is refused:
    - `$ANTLER_HTTP_REPLAY` answers every read from files in a directory it
      names -- the repository's own, if it likes -- so an agent can be shown a
      pull request approved, a build green or a ticket saying anything at all,
      in output nothing distinguishes from a server's. It cannot write
      (`write.Call` refuses every mutation while either seam is set) and it
      reads no credential, so the harm is to what the reader believes and
      then does with it.
    - `$ANTLER_HTTP_RECORD` sends the reads to the real server and writes each
      answer (0600, headers from an allowlist) into a directory it names --
      inside the clone, where the next `git add -A` commits it.
    - On Linux, `$SSL_CERT_FILE` with `$HTTPS_PROXY`. Go's certificate
      verification there trusts the roots the first names (macOS and Windows
      ask the system and ignore it), and `net/http`'s default transport, which
      `newHTTPClient` uses, routes through the second, so a proxy holding a key
      that CA signed reads every request in the clear, credential included.
      The binding above does not help: the host is the right one.

    What such settings cannot do through antler: send a write under either
    seam, aim a credential at another host, or make the TUI write. The same
    file can register hooks, which run commands outright; whether a person
    accepts a repository's settings at all is the harness's question. `env` is
    recorded here because it is the quiet one: it changes what antler does
    without antler running anything of the repository's.

    **For the two seams the mitigation is visibility, not removal.** Every
    command but `antler tui` and the hidden `__` plumbing writes `antler:
    replaying recorded responses from <dir>; nothing here came from a server`
    (or `antler: recording every server response to <dir>`) once on stderr
    before it runs, from the root's pre-run (`sayWhereAnswersComeFrom`); stdout
    is untouched, so `--json` still parses, and an MCP tool's result carries
    the line beside its answer. The TUI, whose stderr is the screen, leads its
    status row with `REPLAY: not live` or `RECORDING` (`seamMarker`).
    Refusing the variable, gating it behind a flag or compiling it out was
    weighed and declined: the suite, `antler tui --fixtures` and
    `dev/tui-walk.py` all run on it, and a build tag would split the binary
    that is tested from the one that ships. **The proxy pair is not mitigated
    at all**: refusing `$HTTPS_PROXY` breaks every network that needs a proxy,
    and pinning roots breaks every one that inspects TLS on purpose. It stays
    open, and written down.
- **One HTTP path, and the JSON/bytes split is load-bearing.** `_response` had
  exactly two callers and `pkg/transport` keeps that shape. The JSON one must
  keep **dying on HTML**: that is not incidental strictness, it is what catches
  an SSO portal answering instead of the API when the VPN is down. The bytes one
  streams an attachment to a `.part` sibling and renames only on success, so an
  interrupted download leaves nothing that looks complete. The `.part` is
  opened `O_CREAT|O_EXCL` and `O_NOFOLLOW`, so a link planted at that name is
  refused rather than written through; a regular file there is a killed run's
  leftover and is removed first. A call that is
  neither belongs beside them, not inside either. `newHTTPClient`'s
  `CheckRedirect` is the same discipline applied to a redirect: a cross-host
  redirect drops every auth header (`PRIVATE-TOKEN`, `Authorization`,
  `Cookie`), not only the two Go's default policy strips, and so does a
  same-host hop from `https` to `http`, where anyone on the path could read
  it; a same-host redirect that stays on `https` keeps the credential.
  **Anything but a `GET` or `HEAD` follows a redirect only when following
  cannot change what is sent or where** (`keepsAWrite`). Go re-sends a
  `POST`, `PUT` or `DELETE` answered 301/302/303 as a bodiless `GET`, and
  `Send` used to return that `GET`'s answer as the write's -- so a write a
  proxy or a moved context path bounced read as done (B3). Those three are
  refused with `errWriteRedirected`, naming the status and the target
  without its query (a login page's `Location` carries session state). A
  307 or 308 asks for the same method and body again, which Go re-sends
  from the buffered body's `GetBody`, so on the **same host and scheme** it
  is followed, credential and all -- GitHub answers a write to a renamed
  repository that way. To another host, or from `https` to `http`, it is
  refused rather than followed with the credential stripped: the write would
  land where nobody chose, or come back as a 401 that reads like a bad
  token. One whose body cannot be sent again is refused too, saying nothing
  was sent twice. A write's refusal says nothing was written, except a
  `303`, which HTTP defines as "done, the result is over there": that one
  wraps `ErrMayHaveLanded`. And because Go hands back a 3xx it did not
  follow (no `Location`, or a body it could not replay) without consulting
  the policy, `attempt` refuses one of those too: a 3xx is below 400, so it
  read as done. The rule is the verb rather than the client method, so
  `PostJSON` -- Jira's search -- gets it as well: a 301/302/303 is refused,
  because followed it became a bodiless `GET` that answered with every issue
  in place of the query's, and a same-host 307 keeps its body and is
  followed. `SendReply` keeps its own policy and hands every redirect back to
  its caller.

  **What is sent to one host is bounded twice -- in flight and per second --
  and both bounds are properties of the HOST rather than of a `Client`.** `internal/cli` builds one
  `transport.Client` per role and a GitLab source answers all three roles from one
  host, so a per-`Client` semaphore would bound each role separately and the
  host not at all -- which is why `pkg/transport/limit.go`'s map is
  package-level and keyed on the source's own authority: a bare hostname in
  every shipped profile, and `host:port` in a test, which is what keeps two
  `httptest` servers from sharing one limiter. Four at a time, narrowed to one
  by a 429 and restored after ten consecutive non-429 responses -- `observe`
  only runs on a response that actually arrived, so a transport error counts
  as neither -- because a concurrency cap does not bound a RATE: it fixes the
  burst a `tea.Batch` fan-out creates, and only the narrowing stops the tool
  re-earning the 429 it was just told about. The count is counted rather than
  timed so that nothing has to inject a clock into a suite that runs with no
  network.

  **The rate is a token bucket at the source's `requestsPerSecond`**, three a
  second with a burst of three unless a profile says otherwise, and the shipped
  Data Center profile's sources say three. It is a budget this tool keeps and
  never a reading of the host: measured on 2026-09-25, that profile's Jira
  advertises a bucket of 50 at 10/s in `X-RateLimit-*` and its Bitbucket,
  behind nginx, advertises nothing -- so pacing to the headers would pace to
  the wrong number on one host and to nothing on the other. A 429 PAUSES the bucket for its
  `Retry-After` (a second when it names none) and empties it, so a retry's
  own wait ending does not hand a full burst straight back to the host that
  refused. The bucket's arithmetic takes the time as an argument, which is
  how it is graded against a table in a suite with no clock. **A loopback
  host is never paced**: the budget protects a server other people share, and
  every `httptest` server in the suite is one nobody shares -- pacing them
  would add a second to any test sending four requests, in packages that
  cannot reset the limiter. The concurrency cap still applies to them. Two
  sources naming one host under different budgets get the slower; a call
  site that builds a `Target` by hand and declares none never slows a host
  that did (`TestAnUndeclaredCallerNeverSlowsADeclaredHost`).

  **The bucket is the MACHINE's, not the process's** (`pkg/transport/shared.go`):
  a host's budget is spent by `antler tui`, an `antler mcp` per Claude session and
  every CLI run at once, and a bucket each would let four processes spend
  four budgets against a server that counts them as one person. It is a small
  JSON file per host under `Options.RateDir` (the command line passes
  `cache.Dir("rate")`, in `internal/cli`'s `cliOptions`; the transport reads
  no environment), read and rewritten under an
  exclusive `flock` for every token, and a 429 in one process pauses them
  all. It is bookkeeping and degrades like the seen file: no cache directory,
  a lock not free within 50ms, a corrupt file or a platform without `flock`
  (Windows) falls back to the process's own bucket -- a fresh burst at worst,
  never a failed read. It lives in the cache because losing it costs one
  burst, which is the cache's own rule. A test that paces
  through the command line must point `$ANTLER_CACHE` at a temporary
  directory, or it writes the workstation's; a `pkg/transport` test passes a
  temporary `RateDir`, and the zero `Options` shares no file at all. **On iOS
  the file is never opened**: `shared_ios.go` makes `sharedFile` false, so the
  limiter keeps the process's own bucket even when a caller passes a
  `RateDir`. An app is one process, and `lockFile` refusing would not be
  enough, because `withShared` creates the directory and opens the file
  before it asks for the lock.
  A waiter that has been told to wait remembers the earliest a token can
  exist (`notBefore`) and does not touch the file before it -- sound because
  another process can only take tokens, never add them. Every release wakes
  every waiter, and without the bound each re-read the file to learn it still
  had to wait: hundreds of file operations for thirty requests, which CI's
  slow disk turned into four seconds of pacing nobody declared.

  **A 429's pause is capped at the 30-second retry ceiling**, in the bucket
  and in the shared file alike. Uncapped, a host asking for an hour queued
  every later request on the machine for the hour with no error -- the retry
  already refused to wait that long, and the pause has to agree with it.

  The slot is held until the CALLER closes the body, because for `Stream` the body read is
  the occupancy, and it is handed back exactly once -- releasing twice lets
  more through than the cap allows, and never releasing shrinks that host's
  cap for the rest of the process with no error anywhere.

  **How long a request may take is decided per call, not by the client.**
  `newHTTPClient` sets no `Timeout`: one covering the body read cut every
  attachment and every Jenkins console at 30 seconds however steadily it
  arrived (D2). `attempt` owns the request's cancel instead, through a
  `watch` started once the slot is held (time spent queueing for a slot is
  not the request's): a JSON call or a write has a 30-second deadline from there to the
  last byte of its answer (`requestTimeout`), an upload its size-scaled
  `uploadTimeout`, and a body read through `Do` -- `Stream`, the CI logs -- an
  idle window that every arriving byte starts again (`idleTimeout`), failing
  with `ErrStalled` and never `ErrUnreachable`, since the host did answer.
  The watch ends with the body's `Close`, beside the slot's release. A
  caller's cancel still never reaches a request already sent: the request's
  context is detached from the caller's, and the watch holds its only cancel.

  **A 429 is retried -- and so is a 403 carrying `Retry-After`, GitHub's
  secondary rate limit, which `throttles` makes one answer for the retry, the
  limiter's pause and `Throttled` alike -- and the discriminator is the CLIENT
  METHOD rather than the HTTP verb.** `do` is reached from `JSONRaw` and
  `PostJSON` directly, from `Stream` and the CI log reads through `Do`, and
  from `Send` and `SendReply` directly. The reads are retried and
  `Send`/`SendReply` are every mutation -- so `do(..., retry bool)` retries
  everything except them. A `GET`-only rule would silently exclude
  `PostJSON` -- Jira's JQL search, which the TUI's issue lists, `antler jql`,
  `antler issues` and `antler mine` all ride on. Three attempts, the host's own
  `Retry-After` or a 1s/2s ladder, and **no retry at all above 30 seconds**:
  waiting half a minute to be refused again spends the user's time and another
  request to learn what the header already said. A refusal names the delay by
  WRAPPING the `StatusError`, never by rewording it -- `Error()` stays
  byte-identical, which is what that type's own comment demands, and
  `errors.As` still finds the code and the delay underneath.

  **The replay short-circuit stays the first thing in `do`**, ahead of the
  body buffering and the loop. Replay touches no network, so a slot taken or a
  retry made there would be the frozen corpus paying for something it never
  asked for -- and that corpus is this repository's specification rather than a
  record of one. Nothing under `antler tui --fixtures` exercises any of this.
- **A caller may carry the requests, never the rules.**
  `transport.Options.RoundTripper` replaces Go's connections for a program
  whose platform should make them. It sits below
  the host binding, `CheckRedirect`, the limiter and the retries, so it must
  return a redirect unfollowed and call `WroteHeaders` once a request may have
  left (`TestACallersRoundTripperCarriesRequestsUnderTheSameRails`,
  `TestACarrierSaysWhetherAWriteLeft`). The reason a request went unanswered is
  `CauseOf`, kept out of the error's chain because a time limit ends in
  `context.Canceled`.
- **Custom fields resolve by name, never by a hardcoded id.** Config override
  first, then the server's own field list, then give up and return absent —
  absent has to stay distinguishable from empty. A field with the same name is
  `customfield_10007` on one server and a different number on any other, so that
  number belongs in nobody's source. The name-to-id map is cached on disk,
  **keyed per source**, because one deployment's ids must never answer for
  another's.
- **Every mutation goes through one gate.** `confirm()`/`write_call()` became
  `internal/write`'s `Call` and `Gate`. The gate **refuses outright when stdin
  is not a terminal unless `--yes` was passed**, and that refusal is the safety
  net that stops an agent writing to shared state. Never route around it. The
  adapters reach it through `forge.Sender`, so "is this a mutation the gate
  saw" stays answerable at one place.
  - **`Confirm` mints, `Call` requires, and the zero value refuses** (#88).
    The two used to be independent functions, so a write that forgot to ask
    compiled and the suite stayed green -- the funnel was call-site discipline
    and nothing else. `Confirm` now returns a `write.Approval` whose only
    field is unexported and which nothing else constructs, `Call` takes one
    and answers `ErrUnconfirmed` to the zero value **before** it checks the
    fixture seams, and `gateSender` carries the token from the command that
    minted it to the adapter's requests. A write that skipped the
    confirmation is therefore refused by the compiler or by the funnel, not
    by review.
  - **The success line comes after the send.** `Confirm` used to print
    `--yes given; proceeding.` before the request, which anything tailing the
    output read as a write that had landed. `Call` prints
    `  --yes given; sent.` after a successful `c.Send` instead. The
    `--dry-run` lines are unchanged byte for byte; they are graded by
    goldens.
- **Server text cannot drive the terminal.** Every byte of text output --
  stdout and stderr, write confirmations and error messages included --
  goes through `render.Guard`, installed once in `ExecuteTTY`. It passes
  newline, tab and CRLF, turns a lone CR into LF so nothing can overprint a
  line, and turns every other control character into U+FFFD -- as it does the
  format characters that reorder or hide text (`render.Spoofing`: the bidi
  embeddings, overrides, isolates and marks, U+200B, U+2060, U+FEFF; ZWJ, ZWNJ
  and variation selectors stay for emoji and real scripts). `render.Line` and
  the TUI's `oneLine` apply the same set. The one
  escape it lets through is the Painter's own closed SGR set, and only while
  colour is on, which is why the guard can sit on the writer at all: a filter
  per print site would have been several hundred call sites, each one a
  place a new field could be printed without it. The residual is stated
  rather than hidden: with colour on, a server string can still switch to one
  of the Painter's colours, and nothing else. `--json` and `--json-raw`
  bypass it, being documents; the TUI and completion scripts write through
  `render.Unwrap`, being a terminal program and code. A SINGLE-LINE field
  (title, summary, name, branch) also goes through `render.Line` where it is
  printed, because the guard keeps newlines for bodies, and a title carrying
  one could otherwise forge a line of antler's own format for an agent to read.
  `person()` does it for every display name.
- **Bookkeeping never fails a read.** Seen state degrades to "treat it as
  empty" on every failure rather than dying: losing the file costs one noisy
  `log` run, and a read command must not fail because a notification file is
  unwritable. One funnel puts ISO stamps and epoch-millis on one scale, so
  anything comparing timestamps goes through it. A save that happens to be the
  first to turn a v1 file into v2 backs up the v1 bytes to `seen.json.v1.bak`
  first, and that backup degrades the same way as everything else here: a
  failed backup is reported and swallowed, never a reason to fail the save
  itself (`(*State).Save`, `internal/state/state.go`).
- **The cache holds only what can be re-fetched.** The field-name map, and
  nothing else. Downloaded attachments go to a per-user folder of the system
  temp directory instead (2026-11-13: fetching one is a read, never queued,
  and its file is a scratch copy). The download location is deliberately not
  the working directory: `antler` is usually run from inside a work clone, and
  ticket content must not land in one by accident. Anything re-fetchable
  belongs in the cache; only state that cannot be rebuilt earns a place beside
  the seen file.
- **A download lands only where antler chose** (`jira.AttachRoot`). The
  attachment commands had `--out` and `--force`, and being reads they reach an
  agent unprompted -- as MCP read tools, and as a Bash spelling the write
  guard approves -- so ticket text could steer one to fetch `.zshrc` into `~`
  or `settings.json` into a clone's `.claude/` (B1). Gating the flag would
  have made a read ask; removing it keeps the command a read and closes both
  routes, and the person moves a file if they want it elsewhere. The folder
  is then the only thing between a download and another account (B2): a
  uid-named folder in a shared Linux `/tmp` is one anyone can make first, so
  `jira.PrepareAttachDir` refuses a link, a folder another uid owns, or one
  its group or others can write, before a byte is fetched. `$XDG_RUNTIME_DIR`
  was preferred on Linux for a while, being per-user by contract, and was
  dropped: the XDG spec reserves it for small files, it is usually a
  RAM-backed tmpfs, and nothing clears it until logout, so a few `--all`
  downloads at up to 100 MiB a file could fill it under every other program
  in the session. The checks make the temp directory safe enough; a squatted
  folder only refuses. Stream's refusal
  to follow a planted `.part` is only as good as that check: in a folder
  others can write, a name can be swapped between the check and the open.
  Because nobody else can write there, a file already present is this
  account's earlier copy, and a re-download replaces it -- the reason
  `--force` went with `--out`.

### Shared flags on either side of the subcommand

`--json`, `--json-raw`, `--max-chars` and `--for` are accepted both before and
after the subcommand, and are **persistent flags on the root**, which is the
whole mechanism. The Python implementation reached the same promise through
`default=argparse.SUPPRESS` and a post-parse fill-in, a trap worth knowing about
only because the promise outlived it: a `runAntler` case in `internal/cli` asserts
both positions, and every subcommand's golden under `tests/fixtures/help/`
carries them in its `Global Flags` block.

`--version` is deliberately **not** persistent. `antler pr 1 --version` has never
printed a version, and declaring it persistently would advertise it in every
subcommand's `Global Flags` as though it did.

### The seen-mark isatty gate

`antler issue` and `antler pr` advance that entity's last-seen mark, and the advance
**does not happen unless stdout is a terminal**. That test is the feature, not a
cosmetic guard: a piped or `--json` read is an agent, and letting an agent
advance the marks would silently consume the change list its human has not read
yet. `skills/antler/SKILL.md` and `AGENTS.md` both promise that behaviour, so
removing the test breaks a documented rail. `log --seen` is the deliberate
exception — an explicit instruction, so it applies through a pipe too.

The list views badge their rows from the same marks, one state read per listing,
and **must not mark**. A list says a thing moved; opening it says you read it. If
`antler pr list` marked what it printed, one scroll would empty `antler log` for
good, and `TestRenderingAListDoesNotAdvanceAnyMark` pins that.

**A TUI notifications section (#127) is the sharpest case of that rule**: its
whole content IS the marks. It is `antler log`'s report through `notifRead`
(`internal/cli/notif.go`), the read half of `runNotif` split out so the tab is
that report rather than a second one, and handed to the TUI as
`Options.Notifications`. Everything that writes -- pruning a moved ping, which
a plain `antler log` run does, and `--seen` -- stays in `runNotif`.
`TestANotificationsSectionLeavesTheStateFileAlone` asserts the state file's
bytes across repeated loads, with a ping planted that a plain run would prune,
and `TestTheTUICannotAdvanceASeenMark` keeps `internal/state` out of
`internal/tui`, so opening a row from the tab marks nothing, as opening it from
any list in the TUI never has. `notifications` is a SECTION role
(`config.SectionRoles`) and not an organisation role: it is absent from
`AllRoles` and from the contract table, because it is composed from the issues
and code roles and there is no server for it to resolve to. It is refused at
load where a code host has no `forge.ActivityReader` -- stricter than `antler log`,
which falls back to `updated` -- because that fallback is the clock measured
wrong on Bitbucket, and a tab quietly missing a comment is the silently wrong
list the section must not be. Bitbucket and GitLab (from its notes and
approvals, #229) satisfy it; GitHub does not, and its refusal lifts the day its
adapter does, with no change to the check. No derived tab is one: a load costs what an
`antler log` run does, a request per repository and per quiet pull request (the
Overview's `Needs you` is that scan, once per load, and marks nothing).

Every reader and writer of the seen marks goes through one of two funnels, and
neither is optional: a read goes through `(*Env).loadState` (`internal/cli/refs.go`),
the one place a v1 key migrates to its v2 ref in memory, and a write goes
through `(*Env).markSeen`, which wraps `loadState` with the isatty gate above
rather than calling `state.Load` directly. A caller that bypasses either reads
or writes a key `loadState` never touched, which is how a v1-spelled mark
stopped matching a v2-spelled row (and vice versa) before task B1. Every state
key is minted through `internal/ref`'s grammar via `refs.go`'s `issueRefKey`
and `prRefKey` — never hand-spelled as `"jira:"+key` or `"pr:"+key` outside
that file, which `TestEveryStateKeyIsMintedThroughTheGrammar` checks.
`loadState`'s v1 migration names the **primary** organisation's sources
(`Config.PrimarySource`), never the acting one's: a first run under `--for`
narrowed to another bound organisation would otherwise rewrite every pre-ref
key to a server it was never written for
(`TestV1KeysMigrateToThePrimarysSourceEvenWhenNarrowed`).

### Bitbucket quirks encoded here

- Drafts are `OPEN` PRs with `draft: true`, not a distinct state, and `antler`
  filters client-side — so `-n` limits what is fetched *before* filtering.
- `PUT /pull-requests/{id}` reads an omitted `reviewers` as "clear the list", so
  the adapter reads the version and re-sends them. Never hand-roll that request.
  This is rail 11, and it lives in `bitbucketv1.Adapter.EditPR`. **GitLab has no
  such rail** — its `PUT` is a patch, so omitting the field leaves reviewers
  alone and sending `[]` would clear them. Same mistake, opposite direction.
  The re-send excludes the AUTHOR alone, never the caller generally — Bitbucket
  refuses the author as their own reviewer, but a reviewer who merely retitles
  a PR must stay on it (writes-review finding F1, verified on PR 977). And on
  Bitbucket alone: GitLab and GitHub let an author review their own pull
  request, and the exclusion applied there took a self-reviewing author off at
  the next edit. `runPREdit` asks the source's kind, so its summary and the
  body it sends agree.
  The other half is GitLab's: a non-nil `reviewer_ids` **replaces** the set, so
  `runPREdit` puts reviewers on the intent only when the edit changes who is on
  the PR (nil otherwise, which Bitbucket answers by re-sending and GitLab by
  sending nothing), and `gitlabv4.Adapter.EditPR` refuses a list with any login
  it cannot resolve, by name, before sending -- a list missing one takes that
  reviewer off.
- Inline comments silently orphan on a wrong line/side pairing instead of
  erroring, so the anchor is validated against the real diff before the user is
  asked to confirm. This is rail 12, in `bitbucketv1.Adapter.PrepareAnchor`, and
  it is the one place in the tool where being wrong produces no error at all.
- The whole-PR diff is capped by a **payload budget**, and past it a file is
  absent rather than cut. The cut is flagged by the payload's own `truncated`
  or by one entry's (`diffCut`), and `bitbucketv1.Adapter.Diff` makes up for
  it only when it is: a `--file` the capped diff lacks is read from the
  per-file diff endpoint on either flag (#205), and an unnarrowed diff has its
  file list completed from the paged `/changes` endpoint (#206) on the
  payload's own, each added file marked `hunksMissing`. Either read failing
  leaves the capped answer, and `filesListed` stays unset so a reader knows
  the list may be short. The `/changes` value shape is the documented one, not
  yet measured on a server.
- **A Data Center server can leave files out with no flag at all** — reported
  on a 601-file pull request whose diff listed some 25 files, not measured
  here. So `PrepareAnchor` asks the per-file diff on ANY miss, flag or not: one
  request, and only where the anchor would otherwise be refused. A range on a
  file found that way is checked against the per-file payload's hunks, the
  payload the file is in. `pr diff` cannot tell such a cut from a whole diff
  without reading `/changes`, which it does not do unasked.
- **`updatedDate` is not bumped by a comment or by a verdict** — measured on PR
  961, whose `updatedDate` read 14:57:48 while its newest comment had been
  posted at 16:34:52 (#91). A push or a retitle moves it; discussion does not.
  So anything asking "when did something last happen here" reads the activity
  feed, not the pull request: `log`'s quiet clock does
  (`internal/cli/notif.go`'s `notifLatest`, `prQuietSince` and
  `prLastActivity`), through the optional `forge.ActivityReader` a host without a feed simply does not satisfy.
  `Code.Comments` is the `COMMENTED` subset of that same fetch
  (`forge.CommentsOf`), so asking both questions costs one request, not two.

**Three hosts, three different anchor contracts, all measured.** None was read
from documentation, and each measurement contradicted something:

| Host | A wrong single-line pairing | Ranges |
|---|---|---|
| Bitbucket | accepted and **orphaned** — the comment vanishes | rail 12 validates both |
| GitLab | **400** on a position it cannot build | `line_code` stored verbatim, wrong or right — and its documented example was **wrong** |
| GitHub | resolves correctly per side; refuses what cannot resolve | accepts a **mixed-side** range that spans nothing |

So `githubv3.PrepareAnchor` is narrower than Bitbucket's on purpose: its only
irreplaceable job is refusing the mixed-side range, because that is the one
thing GitHub itself will not. The rest of it turns the server's own refusals
into messages naming the lines that would work.

`tests/fixtures/anchor/github-cases.json` carries that measurement **and the
mistake made reading it**: a first pass concluded GitHub silently misanchors,
because the probe labelled its cases by intent rather than by what was sent. It
is recorded rather than deleted, because a measurement is only as good as its
question.

**A capability that is not universal does not go in the shared set.** Only
what Jira, GitLab and GitHub all have belongs on `tracker.IssueWriter`;
anything else is an optional interface a caller asks for by type assertion,
refuses by name, and marks "(Jira only)" in its `--help`. Voting is the
worked example: Jira has a vote with `hasVoted`, while GitLab and GitHub have
emoji reactions that cannot say whether *you* reacted. Measured, not assumed
-- see `docs/superpowers/specs/2026-09-21-gitlab-issue-writes-design.md` D4.

### GitLab quirks encoded here, beyond the code host's

The four below were **measured against gitlab.com**, not read, on the precedent
that GitLab's documented `line_code` example was wrong. Each would otherwise
have produced a plausible, wrong implementation, and none is visible in a
small project's responses — which is why a fixture built from one would have
agreed with the wrong reading.

- **`X-Total` is ABSENT on a large result set.** GitLab stops counting past a
  threshold and omits the header entirely; `gitlab-org/gitlab`'s issues
  returned none while its own labels returned 5652. Every other paged GitLab
  endpoint in this toolchain has returned one, so zero is the reading anybody
  would reach for. `tracker/gitlabv4.TotalUnknown` is `-1`, and
  `internal/cli`'s `matchLine` prints the count it has rather than inventing a
  total. Reading it as 0 prints "0 matching; showing 20", which is worse than
  the understatement the second return value exists to prevent.
- **`GET /issues/:iid/notes` is the ACTIVITY STREAM, not the comments.** Each
  bookkeeping entry is flagged `system: true`, and GitLab itself draws the line
  with `user_notes_count`. `Comments` filters those and counts what is left; it
  does **not** filter `internal: true`, because the credential was allowed to
  read a confidential note and hiding what the server was willing to show is a
  different decision from filtering bookkeeping.
- **A merge-request listing is in CREATION order unless told otherwise**
  (#177). With no `order_by`, `gitlab-org/gitlab`'s `state=merged` came back
  by `created_at` descending, and the most recent merge -- an MR sixteen days
  old, merged that minute -- was outside a `per_page=8` window, while
  `order_by=updated_at&sort=desc` put it first; `closed` behaved the same.
  So `forge/gitlabv4`'s `fetchMRs` sends that pair for every state. Without
  it a small `-n` dropped the newest activity, and `--state closed` merged
  two windows by `updated_at` that had each been chosen by `created_at`.
- **A wiki listing is the WHOLE wiki, whatever it is asked** (#176).
  `wireshark/wireshark`'s answered all 974 pages in one 95 KB response;
  `per_page=5` and `page=2` changed nothing, and neither `X-Total` nor
  `X-Next-Page` came back. So `wiki/gitlabv4`'s `Pages` -- the optional
  `wiki.PageLister` the TUI's spaces list enters a project through, because
  `Search` is refused -- sends one request and trims client-side, and the TUI
  asks for every page, since a limit would hide pages and save no request.
  A slug is only unique within its project (`home` is in every one), so a
  page row carries its space, and so does its cache key and its `o` link.

Two more are configuration and vocabulary rather than wire shapes, and both are
refusals:

- **A disabled feature says so in two different ways, and one of them is
  silent.** The wiki answers 403, indistinguishable from a credential lacking
  scope: `tracker/gitlabv4.FeatureRefusal` names both possibilities rather than
  guessing. **Issues answer 200 and an empty array** — measured, and contrary
  to what this phase's own spec D8 predicted, which cited the wikis endpoint as
  evidence for both. That one is indistinguishable from a project with no
  issues, which is the silent wrong answer the phase exists to avoid, so the
  adapter asks the project endpoint on the two paths that are otherwise dead
  ends (an empty list, a 404) and answers `DisabledRefusal`. A project that
  really has issues never pays for the probe, and a probe that fails leaves the
  read alone. The spec carries the corrected table.
- **A query language is named, not assumed to be JQL** (#162).
  `FeatureRawQuery` says `Query.Raw` is honoured; `Capabilities.Language` says
  in WHAT -- `jql`, `glql` or `github` -- and every caller that builds a query
  asks `Speaks(tracker.LanguageJQL)`, because JQL handed to GLQL is a 400 at
  best. `antler issue query` is the one caller sending a person's own query, and it
  checks nothing: GLQL's refusals were measured to be readable sentences
  ("`project or group` is required for work items"), as are GitHub's 422s.
  GLQL, measured on gitlab.com: `POST /api/v4/glql` with `{"glql_yaml": ...}`;
  a work-items query must name a `project` or `group`; `project in (...)` is
  refused ("Lists ... are supported by analytics sources only"), so a listing
  over several repos is one request per repo (`tracker.SearchEach`); a node is
  a GraphQL work item (`state` OPEN/CLOSED, `assignees.nodes`,
  `project.fullPath`), and `iid` is refused as a display field though every
  node carries it. GitHub's per-repo `/issues` refuses `assignee=@me` with a
  422 -- only search knows the word -- so `Mine` resolves the login first.
- **An absence is declared, never approximated.** No `FeatureIssueLinks` (related issues have no link
  *type*, so declaring Jira's feature would be the false equivalence
  `Capabilities` exists to prevent), no wiki `FeatureStructuredQuery`, no
  votes, no attachment list, no custom fields, and exactly two transitions.
  `antler issue attach` is not an exception to that: it is N uploads and one note
  linking them (measured on gitlab.com 2026-09-30), and the note is what shows
  them -- so `Attachments` still refuses rather than reading links out of
  prose.
  `FieldMap` returns an **empty map rather than an error**, because absent has
  to stay distinguishable from empty.

One is **documented, not measured**, and says so in its fixtures:

- **A merge request has no activity feed, so one is assembled** (#229).
  `forge/gitlabv4`'s `Activities` -- the optional `forge.ActivityReader`
  `antler log`'s quiet clock and the TUI's notifications section ask for --
  reads one page each of `/discussions`, `/notes` and the `/approvals`
  document. Every non-system note is an event: on the discussions page a
  thread's opener carries the whole thread, as `Comments` returns it, and each
  reply is a `replied` event of its own, because GitLab stamps replies and
  Bitbucket does not. A resolved thread is a `resolved` event, stamped and
  attributed from the `resolved_at` and `resolved_by` on its notes rather than
  from the "resolved all threads" system note, which names no thread. System
  notes are skipped except "approved this merge request" and "unapproved this
  merge request", the only stamped record of a verdict; a push is not lost by
  that, because the clock takes the newer of the stream and `updated_at`.
  Discussions come **oldest first** with no sort, and every push is one, so on
  a long merge request one page of them drops exactly the newest events; the
  `/notes` page is read `sort=desc&order_by=updated_at` for that reason, and
  supplies every stamp the discussions page did not reach. A note there names
  no thread, so such an event carries no `Comment` -- a lone note passed off as
  a thread would be counted as one -- and the threads stay the discussions
  page's. Three requests per merge request: no single documented read answers
  both questions. `/approvals` has no stamp per approval, so an approver whose
  note is on neither page is an `approved` event with a zero `when`, which
  every clock reader skips. `forge.CommentsOf` skips `replied` and `resolved`,
  so the threads are still the stream's openers. `pr activity`'s whole-stream
  `ActivityFeed` is not implemented here and still refuses GitLab by name.
- **A merge request's diffs are walked page by page** (`forge/gitlabv4.Diff`),
  a hundred to a page and thirty pages at most, stopping at the page that
  holds a `--file` or an anchor's file: GitLab has no one-file diff endpoint,
  so the pages are the only way to a file past the first hundred, and one
  page read as the whole refused it as not in the diff. A list still naming
  `X-Next-Page` at the bound is `truncated`, with `X-Total` as `totalFiles`
  when GitLab sent one -- which, per the first bullet, it may not on a list
  that large. **Not measured**: no merge request past a hundred files has
  been read. GitHub's files listing is walked the same way (`forge/githubv3`),
  with its documented 3,000-file cap checked against the pull request's
  `changed_files`.

### GitHub Actions quirks encoded here

**Written from the documentation, then measured.** Unlike the GitLab and Jira
sections, nothing below was read off a live server when it was written:
`tests/fixtures/github-actions/` is hand-written from GitHub's REST
documentation (its README says so). It was then measured against github.com in
2.39.0 -- every read, and a re-run, a dispatch and a cancel sent for real --
and what the measurement contradicted was corrected in place (the failing
step's log slice, a workflow's newest run in `ci jobs`, GitHub's own `dynamic/`
workflows, a running job's duration). The reasoning is in
`docs/superpowers/specs/2026-11-18-ci-github-actions-design.md` (D1-D10);
what follows is what a later reader would otherwise get wrong.

- **The build number is the run id**, an int64 that is eleven digits today, not
  `run_number`: no endpoint takes `run_number`, and resolving one means paging a
  workflow's runs. `ci.Build.Number` is an `int`, which is 64 bits wide on every
  target. A run id is unique per repository, not per workflow, so `Build(p, n)`
  refuses a run whose workflow is not `p[2]` (by `workflow_id` when the segment is
  all digits, otherwise by the base name of the run's `path`) and, on a branch
  view, one that is not that branch's own run. `Build.Job` is always
  `[owner, repo, workflow]`; a four-segment path is one a person types.
- **The job column shows the workflow**, never the branch or pull request,
  because a repository's pull request has no single job here: `PRJob` and
  `BranchJob` are nil, `ci.RepoBuilds` judges the newest build per job and then
  the worst (`judgeBuilds`), and `IsPRBuild`/`IsBranchBuild` pick a build out.
- **A log is a 302 to another host.** Each job's log is read through
  `transport.Client.Do` (the bytes path; the JSON path rightly dies on text).
  The transport's redirect policy drops every auth header when a hop leaves the
  host, so the token never reaches the blob host -- proven by
  `TestARedirectToAnotherHostDropsEveryAuthHeader` in `pkg/transport`, which this
  package's tests cannot see (they swap in httptest's client). `ci log` reads the
  run first, so a run of another workflow is refused before a log is.
- **A log body is bounded by silence, not by length**: it is read through
  `Do`, whose body fails only after 30 seconds with no byte (`ErrStalled`),
  so a very large job log on a slow link is read to the end, as a Jenkins
  console is. See "One HTTP path".
- **A secondary rate limit is a 403**, as is an exhausted primary one. The
  transport throttles a 403 only when it carries `Retry-After` -- GitHub's
  secondary limit does -- exactly as it throttles a 429 (see "One HTTP
  path"): a read waits the host's own delay and asks again, a write never.
  Waiting the delay is what GitHub asks; a retry before it lifts is what
  extends the limit. The adapter words a 403 whose body names a rate limit
  (`rateLimited`): with `Retry-After` it names the wait and claims nothing
  about retrying, and without it nothing was retried and it says so.
- **A fork's `pull_request` run has an empty `pull_requests`.** In the recent
  views it is kept with no PR, so no pull request claims it; `PRBuilds` matches by
  the pull request's head repository and branch instead. `pull_request_target`
  runs are in no pull-request view and no branch view: they run the base
  branch's workflow in the base's trust context. A pull request whose fork is
  deleted has no head repository (`ci.ErrNoHeadRepository`): the `build:` line
  says so (`unavailable (the pull request's fork was deleted ...)`), neither
  "not built" nor "job removed", and a `--pr` sweep over several repositories
  skips it.
- **Page bounds are named, never silent.** A repository's workflows or a run's
  jobs past 10 pages of 100 is refused (never shown in part, because a log of
  some jobs presented as all would mislead), and so is `Branches`. A run listing
  stops at 5 pages and says "among the newest N" when a search for a branch's
  last run found nothing in them. The repository-wide views (`RecentPRBuilds`,
  the branch views) read one page, the newest 100 runs; a workflow quiet for a
  hundred runs of the others is not seen.
- **Join is identity.** Every repository on the host has Actions, so any
  `owner/repo` a person names is joined and gets a build line; `github.repos`
  only bounds a sweep that names no repository and resolves a bare name. A
  job path of two or more segments that no base holds is walked from the root as
  a named repository; one segment is "no such job".
- **The write guard on repository-chosen bases.** `github.repos` is the code
  role's setting and may arrive in a repository's own `.antler/project.json` or
  marker (reads take it as it is: they read nothing the token could not already
  read through `antler pr`). A write must not: `resolveJob`'s write mode asks
  `Resolution.RepositorySettingsCarry("github", "repos")`, since the effective
  view keeps no per-key provenance, and when it is true a short path is refused
  and the full `owner/repo/workflow/branch` asked for -- the rail Jenkins has
  for `jenkins.folders`, which a repository file may not carry at all.
- **Writes.** A re-run is `POST /runs/{id}/rerun` (all jobs; 201), refused before
  the prompt unless the run is completed and under 30 days old, and
  `RebuildPlan.Note` says "antler sends no parameters" in place of the sentence
  that would claim the run had none. A dispatch is `POST /workflows/{wf}/dispatches`
  with `"ref":"refs/heads/<branch>"` and every input as a string; `Params` reads
  the file at the same `refs/heads` ref, so a tag of the branch's name cannot make
  the inputs shown and the file run two different files. The `refs/heads/` form
  was measured in 2.39.0, on a branch with `/` in its name too. An abort is a
  plain `POST /runs/{id}/cancel` (202; a 409 is a run that finished in between);
  force-cancel is not offered, as it skips `always()` steps. `--from` is refused
  because the run object does not report its dispatch inputs.
- **Why a YAML module.** A workflow's `workflow_dispatch` inputs exist only in its
  file; `ci run` shows every parameter with its value before sending, so the file
  is parsed, not scanned. `gopkg.in/yaml.v3` v3.0.1 parses into `yaml.Node`
  (literal scalar text: `1.10` stays `1.10`; nothing expanded) and anchors,
  aliases, merge keys, tags and multiple documents are refused. Only
  `internal/ci/githubv3` imports it. Upstream is archived; `go.yaml.in/yaml/v3`
  is the maintained successor with the same API, and swapping is an import-path
  change plus a network fetch (see `dependencies.md`).

### Jira Software (agile) quirks encoded here

Published specs are not evidence: these answers come from the server. The
agile API was **measured read-only on a live Jira Data Center server on
2026-11-12**, through `antler board list` / `board show` under
`$ANTLER_HTTP_RECORD`, fewer than thirty GETs in all; the recordings were
anonymised into `tests/fixtures/replay/boards/` and the raw ones deleted. The
conformance walk (`internal/conformance`, Task 1's agile entries) agreed with
the server on every path but one, and on that one the vendored
`jira-dc-11.json` was right: it lists no quickfilter path, and the known-
unmatched entry for it was removed with the request.

- **Q1, board list (`GET /rest/agile/1.0/board?projectKeyOrId=`)**: items
  carry `id`, `name`, `type`, `self` and **no `location`** (none of a
  project's boards had one, nor does the configuration). So whether a board
  located elsewhere is listed cannot be told from the response.
  `internal/cli`'s `boardLocated` keeps every board when none is located,
  which on Data Center is always; the text listing leaves out the empty
  project column.
- **Q2, board types**: `scrum` and `kanban`, scrum the large majority.
- **Q3, configuration (`board/<id>/configuration`)**: carries `name` and
  `type` (`tracker.BoardConfig.Name`/`Type` read them);
  `columnConfig.columns[].statuses[].id` are JSON **strings**; `subQuery.query`
  is present on the kanban board only; a kanban `Backlog` column can hold no
  status at all; `estimation.field.displayName` is `Story Points`.
- **Q4, sprint dates (`board/<id>/sprint?state=active`)**: RFC 3339 with
  milliseconds and a colon in the offset (`2006-01-02T15:04:05.000-07:00`),
  unlike an issue's `updated`. `parseAgileTime` tries RFC 3339 first. Two
  sprints were active at once on one board, one of them weeks past its end
  date. "Ending first" alone would show the overdue one, so (a decision, not
  a measurement) the shown sprint is the one whose start..end holds now,
  else the one ending first, ties to the lower id (`client.PickSprint`).
- **Q5, board issues (`board/<id>/issue?jql=`)**: `ORDER BY updated DESC` is
  honoured (the one card asked for was the newest of the same search's), and
  `total` counts the JQL's matches on the board. So the activity read stays
  one card per board, `maxResults=1`. The read used to ask for `updated` twice;
  `BoardIssues` now sends each field once.
- **Q6, kanban read with the sub-query applied**: `total` was in the tens of
  thousands, and the first page, in rank order, was all finished issues: the
  measured board kept Jira's default sub-query, which hides only released
  versions. So (a decision, not a measurement) every card read of `board
  show`, scrum and kanban, ANDs `statusCategory != Done OR updated >= -14d`
  (`boardDoneWindowJQL`, through `jqlAnd`: only the last part's ORDER BY
  is kept; a sub-query's is dropped), as Jira's kanban "hide completed
  issues older than 2 weeks" does; `total` counts what the board shows. The `--mine` activity read already excludes
  Done and does not take it.
- **Q7, placement**: every card's `fields.status.id` (a string) was one a
  column holds; no card was unplaced.
- **Q8, story points**: `Story Points` resolves by name; its value is a JSON
  number (`8.0`), `null` when unset, and can be **absent from an issue**
  altogether. All read as no points. `jira.fields.story_points` (a field id)
  overrides the name.
- **Q9, quick filters (`board/<id>/quickfilter`)**: **404** on a board whose
  configuration and sprints had just answered 200 — Data Center's agile API
  has no such endpoint. `jirav2.QuickFilters` refuses by name before any
  request (`tracker.ErrNoQuickFilters`), and `board show --quick-filter` is
  refused with it before any card is read.



### The antler-queue mod's write rail

`mod/queue/cli.ts` is the only file in the mod that runs anything, and what it
runs on its own account is a read (`__classify`, `__write-tools`, `__write-argv`,
`context --json`, the guard's `--list-writes`, and git's `rev-parse
--git-dir --git-common-dir` and `worktree list --porcelain`, which find a linked
worktree's main working tree), and the pull request review routine's own
calls, each its own guarded function that calls `$.process.run` itself, never
`run`: `antlerJson` (an antler read through the same classify gate as
`readField`), `gitRead` (only `diff`, `show`, `log`, `grep`, `merge-base`,
`rev-parse`, `ls-tree`, `cat-file`; the long options it refuses, because they
can run a program or write a file, are listed once, as `GIT_REFUSED_LONG` in
`mod/queue/cli.ts`, and `refusedWhy` there refuses `-c`, any long option whose
name is a prefix of a refused one or starts with one, any single-dash bundle
containing `O`, and any argument containing a `%G` format; the routine's own
diffs pass `--no-ext-diff --no-textconv --no-color`, so no diff driver or
textconv filter of the person's runs), `gitFetch` and
`pinReviewed`, and `interdiff` (`diff -u` of two
patch files). Whether a read failed because the server is out of reach is told
by the program's own words for it alone (`isAntlerOffline`: antler's exit 3,
`host unreachable`, a rejected token, `HTTP 403 from`, an SSO portal's HTML;
`isGitOffline`: git's own network lines), never by what else it printed: an
anchor refusal lists the changed paths, line numbers and the pull request's
number, which can spell `tls` or `401`. A dry run refused as a chain is queued
is never read for it; the head read is made again instead. `fetch` and `update-ref` write the person's clone's local refs
only (remote-tracking refs, and `refs/pr-review/*`, never pushed), never its
working copy, and the routine's process calls are these functions and no
others, because a `$.process.run` from a
hooks module is not a Bash tool call and the write guard never sees it. (The
status band's read table, `mod/antler.ts`, went with the band.) Beside those it runs
`antler __snapshot`, the one non-read before a decision: it copies a queued
write's input files and later verifies them. The mod has exactly one way to
run a write: a queued item (a plain write, or a step of a `request_writes` chain) whose
`antler __classify` gave a non-empty `effectiveScope`, sent by the single
function that appends `--yes`, which needs a decision token only the decide core
(`mod/queue/decide.ts`: typed commands, the list's menu and dialog) mints.
That mirrors `write.Approval`; `tests/test_mod_send_site.py` pins that single
site, and that cli.ts's `run` (which runs any argv, and most queued writes
take no `--yes`) is imported by model.ts alone and called only by `send` and
`runPreview`, by source scan, since the mod's test kit has no filesystem. A preview
(`<argv> --dry-run`) runs only once `__classify` reads that argv as a dry run
with no `parseError`: after a flag that wants a value, `--dry-run` is the
value, and the "preview" would be the write. The human's agreement is the press, not a
terminal, so the guard is bypassed for queued writes and the stored item (one
argv, one body, one preview, one working directory) stands in its place.
The working directory is where the write was queued, except that a `shared`
write with a dry run queued from a linked git worktree is stored with the
main working tree when the same dry run there gives byte-identical output and
the same exit code (`lastingCwd` in `mod/queue/prepare.ts`), so removing the
worktree before the decision does not fail it. That is safe only because the
approval's re-check runs in the stored directory and is compared with the
stored preview: never store a directory whose preview differed, never move a
`local` or `config` write (it changes this machine's own state, which the
directory can decide, and most have no dry run to re-check), and keep a chain
in one directory that every step's preview was made in.
Three scopes queue, not one: `shared`, `config` and `local`, by
`effectiveScope` (a write made by a flag, or by `-o`, counts, and a write
command's read form -- `issue transition <key>` with no target, `issue link
--types`, declared as `writesFromArgs` and `readsWith` on its registration --
does not, so a listing is never queued), in every
directory and from subagents; `auth` stays with the guard, and `log --seen` is
answered and never sent, because a send from the mod is not a terminal and
would mark nothing. `--yes` is appended only for a command whose `__classify`
said `hasYes`, and a preview is a dry run only where `hasDryRun`; otherwise the
item carries the command's `short` description. A write that reads files
(`inputFiles`) has them copied at queue time by the hidden
`antler __snapshot` into the state directory (not the cache: a pending write
cannot be re-made once the original changes), and the argv sent names the
copies. The digest of each copy is recorded with the item and checked by
`__snapshot --verify` inside `send`, before anything runs, so a copy replaced
after the person saw it fails rather than being sent; `__snapshot` is a
`config` entry in `__write-commands`, so the guard asks when an agent runs it.
The copies are removed after the outcome. A compound line is refused rather than queued, since the
mod stores one argv and the guard cannot see a queued send: the mod learns
which writes the line holds from `hooks/antler-write-guard --list-writes`
(the guard's segmenting, so the mod grows no shell parser), and a line the
guard cannot read counts as holding one. The UI is activated at session start
where antler is placed and from the first queued write elsewhere.
`mcp__antler__request_writes` and `mcp__antler__queue_remove` must never match
the guard's auto-allow prefix `mcp__plugin_antler_antler__`; a guard test pins
it. `queue_remove` withdraws only a `waiting` item the calling agent queued, in
one compare-and-set with the presses (`withdraw`), so it can never take back a
write a person approved or one being sent.

Each write command is also a tool, `mcp__antler__<group>_<verb>` (deferred, but for
the few written most, `EAGER` in `mod/queue/tools.ts`, so agents read their
arguments from a schema rather than `--help`), built
by the mod from two hidden commands: `antler __write-tools` (one tool per write
command, from the registry: name, description, input schema, scope, body flag)
and `antler __write-argv <tool> <json>` (the argument-to-command-line mapping,
with any body on stdin; it refuses unknown and queue-owned arguments and sends
nothing). A `request_writes` entry given as `{tool, args}` is built by the same
code (`mod/queue/toolwrite.ts`, which neither caller's module is imported by),
then checked as a command line is and as the tool's call is, so a chain step
cannot be a write its tool would not queue. The guard allows those exact names (and `request_writes` and `queue_remove`) by name, not
by prefix, because nothing reaches a server from the call itself: the mod only
queues it (`wait` is ignored; nothing blocks), so the queue's approval
is the only one and a second guard prompt would be a duplicate. Design reasoning:
`docs/superpowers/specs/2026-11-02-antler-write-queue-design.md`, D1-D11, and for the widening to every non-read,
`docs/superpowers/specs/2026-11-02-antler-write-queue-everything-but-reads-design.md`.

`/antler-auto-approve` keeps it too: the person's typed command is the
approval, given in advance, and `mod/queue/auto.ts` spends it through the decide
core's `approve` alone. An agent cannot type it (`person.ts`, and the guard
asks about a line that would), and `bypass` cannot be a setting. Its design is
`docs/architecture/write-queue.md`, "Auto-approve".

The PR review routine's items (`docs/orchestrator.md`) keep the one gate. A
routine chain's preflight (the expected head, and every step's dry run again)
is data on the item that the one runner honours before any step, not a second
send path. `/antler-orchestrator approve` is a typed decision like
`/antler-approve-all`, over the routine's waiting chains only: it calls the
decide core's `approve` (`approveRoutine` in `mod/queue/commands.ts`), never a
send of its own. A routine item's outcome goes to the routine's sink, never to
`$.prompt.submit`. The review agents' tool gate lives in `mod/review/gate.ts`
and reuses `cli.ts`'s git refusal rules (`gitArgsRefusal`), so a refusal added
there holds for both. The agents run in the clone's git directory, never its
working tree (`spawnAndWait` refuses any other `cwd`): git has no working copy
there, so a read that names no commit fails rather than reading the person's
files, and the gate refuses the reads that still reach the index (`--cached`,
`--staged`, a `:path` with no revision). That holds only while git finds no
working tree from the git directory, so `roundGate` asks it (`workTreeFrom`:
`rev-parse --show-toplevel` there, which exits 128 for a plain clone and a
linked worktree, or answers an empty line before git 2.25) and refuses a clone
that answers with a path: one whose config sets `core.worktree`, as every
submodule checkout does. `/antler-orchestrator on` asks the same before it
takes the clone it runs in.

### The write set is data, and the prefix is its second spelling

`registration.writes` carries a `writeScope` — `shared`, `local` or `config` —
and `antler __write-commands` emits it. The `"WRITE: "` prefix on a help string
still exists for a person reading `--help`, and
`TestTheWriteSetAndTheWritePrefixAreOneFact` fails the build when the two
disagree, so a new write command cannot arrive with only one of them. That
matters because the missing half is silent: a command with the prefix and no
scope is a mutation no harness gate knows about.

`TestTheSharedWriteSetIsTheOneAGENTSEnumerates` grades the set against
the list in `AGENTS.md`, which is why adding a write command means editing that
prose and its count, as it always did.

The write guard consumes the data, and was the reason the emitted shape is a
contract while it was a Python script asking the binary for it. It is `antler
__guard` now (`internal/guard`, run by the `hooks/antler-write-guard` front),
and reads the same registry compiled in, so the guard and the document cannot
describe different binaries; `__write-commands` stays the contract for every
other harness's gate. The guard's cases are `tests/fixtures/guard/cases.json`:
every call the Python guard's suite made, recorded with the Python's answer
before the port replaced it (ruling R-5.1: black-box parity on every case, 1550
comparisons, before the Python file went). Stub documents in it describe small
write sets; the cases that name `real` run against the registry itself.

**The guard approves as well as asks, and `mutatingFlags` is what makes that
safe.** A PreToolUse `allow` runs the whole command line unprompted, so
`Approve` grants one only when every segment is accounted for: an `antler` call
absent from the write set (or under `--help`/`--dry-run`), a bare `cd`, or one
of a short list of stdout-only filters, with nothing the shell would expand or
redirect. A filter counts only on the reading end of a `|` from `antler`, and only
with flags on its own allowlist: a filter is a read of whatever file it is
pointed at, and an `allow` skips the harness's question about that file, so
`antler whoami; head ~/.ssh/id_ed25519` would otherwise launder one. A path to
`antler` is never approved after a `cd` on the same line, because the guard
resolves it against the directory the harness reported and the shell against
another one -- another worktree's build, whose write set nobody read.
Three reads are never approved either, and left to the harness's own prompt:
`antler tui` and `antler mcp`, which wait on a stdin nothing answers, and
`antler setup detect` (`neverApprovedPaths`), which sends anonymous requests
to any host and port it is given and hands the verdict back. It is off the MCP
server for that reason (amendment 13 of the setup design), and an outright
`allow` here would have been the same door left open. The setup writes' dry
runs stay approved because they no longer probe without a terminal: `setup
add`/`setup edit --dry-run` leave the deployment to the write itself unless
`--deployment` says it.

**The guard runs in every directory, not only where antler is set up (#199).**
Scoping it by working directory was asked for and refused: a default
organisation, or `--for`, lets `cd /tmp && antler pr merge 940 --yes` reach a
server from anywhere, so a guard that stood down outside an antler project
would wave through exactly the unattended write it exists to catch. What #199
legitimately wanted -- no cost and no noise outside antler work -- comes from
the cheap exit instead: a Bash line that does not mention a program name
(`MentionsAProgram`, after removing quotes, backslashes, `$` and line
continuations, case folded) gets no decision without building the write set or
classifying anything. The check keys on the name anywhere in the line, never in command
position, so `eval "..."`, `sh -c '...'`, a path ending in `/antler`, the
legacy names and the retired flat aliases all still reach the full reading. A
command word from a variable set outside the line (`$CMD pr merge 940`) names
nothing to find, and is the shell-alias class `internal/guard`'s package
comment puts out of scope, with the rest of that list. A quoted heredoc's body is prose and is not read either, which was the
other half of the same issue.

**A group's alias is in the document too, as `aliasPaths`.** Were `lg` a cobra
alias on `log`, `antler lg watch` would be `antler log watch`; an alias on a group
is not one of `aliases`, because the guard reads those as words naming the
command wherever they appear and `lg` alone would be the read `antler log`.
Without the field the guard read such a spelling as a read and approved it --
`log`'s old name, `notif`, was the case, and an alias on a group of shared
writes would have let every write in it run with `--yes` unasked. No group
carries an alias now that `notif` is gone, so the list is empty, and the tests
plant one (`withGroupAlias`) to hold what it must do.
`TestEverySpellingOfAGroupedWriteIsInTheDocument` walks the tree cobra built
rather than the registry the emitter reads, and an entry
without the field (an older binary) means approve nothing, like `mutatingFlags`.
`Flag.Mutates` is invisible to the write set by design, so the document carries
those flags as `mutatingFlags` -- without it `antler config --init --force` would
be approved as the read `antler config` is. Its absence (an older binary) means
approve nothing, never "none mutate". `TestTheWriteCommandsDocumentNamesEveryMutatingFlag`
pins the list by value so a new Mutates flag gets looked at. The guard also
approves every tool of the plugin's own MCP server, matched by the
`mcp__plugin_<plugin>_<server>__` prefix that `TestTheMCPPrefixNamesThisPlugin`
keeps in step with the manifests -- rename the plugin and both move together.

`antler __write-commands` is Go-only, the same way `antler context`, `antler tui` and
`antler fields` are: `bin/antler-py` has no counterpart, and `dev/parity.py`
deliberately carries no case for it. There is nothing to grade against --
Python never had a write registry to emit, only the `"WRITE: "` prefix and the
`write_*.py` naming convention this command replaces for gating purposes.

`Flag.Mutates` is a narrower, fourth fact beside the two above: a flag that
turns an otherwise-read command into a write (`log --seen`, `context --init`,
`config --init`/`--force`), so `antler mcp` must never offer or accept it, but the
bare command still reads and never carries the `WRITE: ` prefix for it.

`Flag.Endless` is its sibling for a different hazard: a flag that makes a read
run until it is stopped (`pr activity --follow`). `antler mcp` drops and refuses
it for `antler tui`'s reason, because a tool call that never returns wedges the
server. The write guard still approves it as the read it is, which is why
`SKILL.md` and `AGENTS.md` tell an agent never to run it in the foreground.


### The public API's boundary

`pkg/` is the part of this repository an app outside it may import (#260). Four
rules keep it that, and each is a rule because a convention would not survive
the first convenient import. `TestPkgImportsStayInsideTheBoundary` (in `pkg/`,
a test-only directory) enforces them from source, with `go/build` selecting
files as the compiler would for `GOOS=ios`, so it needs no toolchain run and no
network. `TestTheBoundaryBites` plants a tree for each breach and requires it
reported, so a walk that silently stopped seeing imports cannot pass the first.

- **A non-test file under `pkg/` imports the standard library, other `pkg/`
  packages, and `internal/{envvar,version,bitbucket}` only.** Those three are
  CLI conveniences the CLI also uses, and each imports nothing else from the
  module, so moving them would have made a convenience part of the API. The
  closure of `pkg/...` under `GOOS=ios` reaches none of
  `internal/{secret,term,write,state,cli,tui,mcp,pack,ci,create,jira,render,conformance}`.
  The one that matters is `internal/write`: a file that cannot name
  `write.Confirm` cannot construct, skip or weaken the CLI's confirmation, so
  **the gate stays out of `pkg/` structurally, not by review**. For the same
  reason `pkg/` ships no `Sender`: `forge.Sender` and `tracker.Sender` are
  declared there, and `gateSender` in `internal/cli` implements them over
  `write.Call`. A direct sender in `pkg/` would be one import away from a
  command that skips the confirmation. A caller that wants its own writes
  builds its own, and `pkg/client` opens a writer only with a `send` function
  its caller supplies.
- **No third-party module.** A `pkg/` dependency is a dependency of an app's
  build, and the app is not this repository's to constrain.
- **No cgo.** `CGO_ENABLED=0` skips a cgo file, so `dev/check-ios-build.sh`
  would pass over one that a gomobile or Xcode build, which has cgo on, would
  compile with its imports. The test therefore reads with cgo enabled for file
  selection, and reports the cgo file itself.
- **A test file may import internal test doubles** (`secret.Fake`), because a
  test is not built into a consumer. `pkg/transport`'s own tests are the
  exception and use a local fake: `internal/secret` imports `pkg/transport`
  for `Credential`, so the other way round would be an import cycle.

**Host binding is a property of `pkg/transport`, not of the store** (the
credential-binding rail, above). The store a caller supplies never judges an
unbound credential, so `transport.New` refuses any credential not bound to
the host it sends to, and the vault's judgement stays in
`internal/secret.Credentials` where the desktop fact it rests on is knowable.

**The machine-wide rate file is off on iOS** (the bucket paragraph in "One HTTP
path"): the degrade is the process's own bucket, which is what a platform with
no `flock` already got. `TestTheSharedRateFileIsNotBuiltForIOS` pins that the
iOS file set excludes the lock and includes the `false` constant.

`pkg/` is also inside the boundary scanner and the no-embed rule, which walk
the repository root: a profile is configuration, never `//go:embed`ded, there
as everywhere.
