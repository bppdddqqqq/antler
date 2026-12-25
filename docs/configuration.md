# Configuration reference

New to antler? Start with [Getting started](getting-started.md): one
workspace through `antler setup`, and how to check it. This page is the
reference behind it.

**A profile is configuration**, like an `rclone.conf` or a `.env`: one file that
declares itself — its name, its sources, organisations and projects — and
`antler` reads whatever is installed. Nothing is compiled into the binary, so
`antler` knows no organisation until a profile for it is installed. This is how
to point it at **yours** — your Jira, your GitLab, your GitHub — without
editing the repository.

```sh
antler profile import acme.json   # validate it, install it under the name it declares
antler profile list               # what is installed, and where
antler profile show acme          # one profile's file, as written
antler profile remove acme        # take it away
```

`import` refuses a profile whose schema it does not read (and says when the
file is newer than this `antler`), one carrying a key unknown at a schema
this `antler` knows (a typo, which the refusal names; an integer `"schema"`
only warns — see [Schema versions](#schema-versions)), one naming a source or
organisation nothing installed declares, one giving a credential key to a
host another installed profile or pack already gives it to a different host
(see [the credential-key rule](#one-credential-key-one-host)), and one that
would replace an installed profile — pass
`--force` for that, or `--if-absent` to keep what is there. A forced import
that moves a source to a new host while keeping its credential key prints
that move, naming the host the key will now be sent to. `./install.sh`
runs `antler profile import --if-absent` on a checkout's `profiles/`, and
`./install.sh --force` replaces them.

An organisation that hands out its profiles and skills to several people
can ship them as a **pack** instead: a versioned directory installed from
git or an archive with `antler pack add`. See [Packs](#packs).

A project of an organisation's — its repositories, its project key — is a
**project config**, a small file of its own, kept centrally or committed to
the project's repository where the organisation allows it. See
[Project configs](#project-configs) and [Trace](#trace).

Nothing here needs a rebuild. Configuration is read at every run.

## The model, in four words

| Term | Is |
|---|---|
| **source** | where the work is actually done — a Jira, a Bitbucket, a GitLab. Infrastructure, with its own host and its own credential. |
| **organisation** | the compounding of sources: who the work is provided *from*, and what takes a product end to end. |
| **role** | which source answers for `issues`, for `code`, for `wiki`, for `ci`. A command addresses a role, never a host. |
| **project** | narrows an organisation's settings — its repositories, its project key — usually to a directory on disk. |

A source and an organisation can be the same company wearing two hats: it runs
the infrastructure *and* it takes projects end to end. That is normal, not a
modelling accident.

## Where configuration comes from

Two layers, and a CLI flag beats both:

```
your profiles  <  your config  <  --flag
```

**With one qualification that matters once you have more than one
organisation: precedence is by SCOPE, not by which file a value came from.** A
project and a `.antler.json` marker each name the thing they apply to, so
they beat a bare section in your config, which names nothing:

```
organisation defaults  <  your config's bare sections  <  a project's settings
  <  your config's projects.<name>.settings  <  a marker  <  --flag
```

| Layer | Lives in | Holds |
|---|---|---|
| Your profiles | `~/.config/antler/profiles/*.json`, each installed pack's `profiles/*.json`, and every directory on `$ANTLER_PROFILE_PATH` (colon-separated) | your sources and organisations (and, deprecated, projects) |
| Project configs | `~/.config/antler/projects/*.json`, each installed pack's `projects/*.json`, or a clone's own `.antler/project.json` | one project each: its organisation, roots and settings — see [Project configs](#project-configs) |
| Your config | `~/.config/antler/config.json`, or `$ANTLER_CONFIG` | which organisation is yours, where your clones live, and per-setting overrides |

**The profile search path, in order.** Every directory on it loads — this is
not a "first one wins" lookup — and on a name clash the later one wins, which
`antler context` reports:

1. `~/.config/antler/profiles/` — what you installed with `antler profile import`
   (`$XDG_CONFIG_HOME/antler/profiles/` when that is set);
2. each installed pack's `profiles/`, in pack-name order
   (`~/.config/antler/packs/<name>/profiles/`);
3. every directory on `$ANTLER_PROFILE_PATH`, in the order written. A profile
   there may add sources and shadow a name, but one claiming a credential key a
   profile read before it uses at a **different host** is not read, and
   `antler context` says why: the variable is environment, which a cloned
   repository's `.claude/settings.json` can set, and it must not be able to
   send your token somewhere else. For the same reason a profile there may
   give a `projects` block only to organisations it declares itself, and
   declares first -- re-declaring the name of one a profile or pack read
   before it declares does not count; a block naming any other is not read, and `antler context` names it, since a
   project's roots are where `./install.sh` enables that organisation's
   plugin.

So a pack can shadow a profile you imported by hand — the expected migration
once an organisation starts shipping one — and `$ANTLER_PROFILE_PATH` can
shadow either for one run. The user directory and the path are read as packs
with no manifest: `antler pack list` lists each one that holds a profile as a
`(no manifest)` row.
The packs directory follows `$XDG_CONFIG_HOME`, never `$ANTLER_CONFIG`.

**Moving `$ANTLER_CONFIG` moves the vault with it.** `VaultPath()` is
`credentials.enc` beside whatever `config.json` is in play, so pointing
`$ANTLER_CONFIG` at another file looks for the credentials in that file's
directory too. It fails *selectively*, which is what makes it confusing: a
credential stored before the vault existed still resolves through the legacy
per-source fallback in the OS credential store, while anything added since
simply vanishes. Set `$ANTLER_VAULT` alongside it to keep the real one.

**No variable can send a stored credential to another host.** Each
credential is bound to the host it was stored for — see [One credential, the
host it was stored for](#one-credential-the-host-it-was-stored-for) — so
`$ANTLER_CONFIG`, `$XDG_CONFIG_HOME` and `$ANTLER_PROFILE_PATH` can change
which profiles load, but not where a token already in the vault goes.

**Your own organisation goes in a profile, not in the config file.** The config
file is for facts about *you* — which organisation is yours, your reviewer
tags, a project key you want to override for a while. The profile is for facts
about the *place*.

## Setting up your own organisation

**Start with `antler setup`** -- [Getting started](getting-started.md) walks
through it. It writes an ordinary profile under `~/.config/antler/profiles/`,
the same file this page teaches you to write by hand, so everything below
applies to it. For an agent or a script the same engine is the flag commands
(`antler setup add`, `detect`, `edit`, `remove`, `default`); see
[Setting antler up](antler.md#setting-antler-up-antler-setup). A profile
`setup` wrote can be changed again with `antler setup edit` or the menu; one
it cannot read back without loss (two organisations, a `projects` block, the
`ci` role, a key it does not model) is yours to edit by hand, and `setup`
says so: `cannot be edited here: <why>`.

**Or start from an example.** `examples/profiles/` in this repository (and in
a release archive, beside the binary) holds one
profile per common setup, at the current schema, with a placeholder wherever
your value goes and a `description` naming each one. `antler setup`'s menu
offers them under *Start from an example*, asking for the values and writing
the result after a preview. By hand:

| File | Organisation (`--for`) | Roles |
|---|---|---|
| `github.json` | `github` | GitHub.com: `code` and `issues` |
| `gitlab-com.json` | `gitlab` | gitlab.com: `code`, `issues` and `wiki` |
| `atlassian-cloud.json` | `atlassian` | Jira Cloud (`issues`) and Confluence Cloud (`wiki`) on `your-site.atlassian.net` |
| `jira-confluence-dc.json` | `datacenter` | Jira (`issues`), Bitbucket (`code`) and Confluence (`wiki`) Data Center, on hosts under `example.com` |

Each one installs as shipped, placeholders and all:

```sh
antler profile import examples/profiles/github.json
```

Then edit the installed copy — `antler profile list` says where, normally
`~/.config/antler/profiles/github.json` — and replace the placeholders:
`your-account/your-repo`, `your-site.atlassian.net`, `YOURKEY` and the like
(`antler setup edit <name> --jira <your site>` replaces an address for you).
`your-site.atlassian.net` and the hosts under `example.com` can each be a
stranger's real server, so antler refuses `your-site.atlassian.net` as an
address (`antler setup` and `setup add` do, by name), and no token is asked
for, stored for or sent to any of them: `auth add`, `auth setup`, every read
and `doctor.sh` name the `setup edit` that replaces the address instead.
`antler` reads the file at every run, so there is nothing to re-import; a
mistake in it is refused by name on the next command. The credential keys
(`github-token`, `atlassian-cloud-token`, ...) name no organisation and can
stay as they are, then `antler auth setup` asks for each token. Rename the
profile, its organisation and its credential key only to keep two accounts on
the same service apart.

**Or write one from scratch.** One file, then `antler profile import` it.
This example gives Acme two roles — Jira Cloud for issues, GitHub for code:

```jsonc
// ~/.config/antler/profiles/acme.json
{
  "schema": "3.0",
  "name": "acme",
  "description": "Acme: Jira Cloud for issues, GitHub for code.",

  "sources": {
    "acme-jira": {
      "kind": "jira",
      "host": "acme.atlassian.net",
      "credentialKey": "acme-jira-token",
      "contract": "jira-cloud"
    },
    "acme-github": {
      "kind": "github",
      "host": "api.github.com",
      "credentialKey": "acme-github-token",
      "contract": "github-saas-v3"
    }
  },

  "organisations": {
    "acme": {
      "roles":    { "issues": "acme-jira", "code": "acme-github" },
      "defaults": {
        "jira":   { "project": "ACME" },
        "github": { "repos": ["acme/widgets"] }
      }
    }
  }
}
```

A project of Acme's goes in a [project config](#project-configs) of its own,
not in this file: a profile's `projects` block still loads, but is deprecated.

Then tell `antler` this one is yours, because more than one organisation is now
installed:

```json
// ~/.config/antler/config.json
{ "defaultOrganisation": "acme" }
```

And store the credentials the sources named — in a real terminal, because
`antler auth` prompts with echo off and refuses when stdin is not one:

```sh
antler auth add acme-jira-token
antler auth add acme-github-token
antler auth list                    # what is configured, and who each authenticates as
antler auth test                    # check each against its server
```

`antler auth setup` prompts for whichever are missing, which is easier than
naming them one at a time. Press Enter at a prompt to skip a credential you
do not need.

**An Atlassian Cloud credential needs your email too**, because Cloud
authenticates as `base64(email:token)`; Data Center, GitLab and GitHub send
the token alone. `antler auth add` and `antler auth setup` ask for it before
the token (or take it from `--account`), and store it with the credential in
the vault -- it is an identifier, not a secret. Replacing the token with
`--force` keeps the email already stored, and says which; to change the email,
run `antler auth add <source> --account <email>`. A profile has no place for it: an
`accountEmail` in a profile is ignored, since which account is yours is a fact
about you rather than about the place. `sources.<name>.accountEmail` in your
own `config.json` is still read, as a fallback for a credential stored without
one.

### The profile's own keys

| Key | Required | Means |
|---|---|---|
| `schema` | yes | the schema the file is written for, `"major.minor"` as a string — see [Schema versions](#schema-versions). |
| `name` | yes | the profile's name; `antler profile import` installs the file under it. |
| `description` | no | free text for whoever reads the file. |
| `confidential` | no | `true` marks a profile whose hosts and names must never appear in antler's own source code or any other file of its public tree; it changes nothing at run time. `antler setup` writes `true`. |
| `sources` | no | the servers it declares, by name — below. |
| `organisations` | no | the organisations it declares, or lays defaults over — each with `roles`, `defaults`, and optionally `alwaysShowFields` (custom fields `antler issue` always shows), [`trace`](#trace) and [`extends`](#an-organisation-that-extends-another). |
| `projects` | no | [deprecated](#profiles-projects-blocks-are-deprecated): a project belongs in a [project config](#project-configs). |

### The source fields

| Field | Required | Means |
|---|---|---|
| `kind` | yes | `jira`, `bitbucket`, `confluence`, `gitlab`, `github`, `jenkins`. Also the section name its settings are keyed under. |
| `host` | yes | hostname only, no scheme and no path. |
| `credentialKey` | yes | the name the credential is stored under. Yours to choose; make it unambiguous. |
| `contract` | recommended | which API contract to hold it to — see below. Omit it and the deployment is assumed to be Data Center. |
| `version` | no | the product release you expect the server to run, such as `11.2.1`. It changes no request; `./doctor.sh --dev` lists it beside the source's contract. |
| `public` | no | `true` for a host that is a multi-tenant service as a whole -- `gitlab.com`, `api.github.com` -- rather than an organisation's own machine. It words the failure when the host does not answer: a public GitLab is told to check the network or the host's status page, while a GitLab left unmarked is asked whether the VPN is up, as a Data Center server always is. Atlassian Cloud and GitHub need no mark for that. `antler setup` sets it for github.com and gitlab.com. |
| `sharedDomain` | no | the multi-tenant domain an organisation's own host sits under -- `atlassian.net` for a Cloud site. It changes no request. `antler setup` sets it for an Atlassian Cloud site. |
| `requestsPerSecond` | no | the most requests a second `antler` sends this host, from every `antler` process on the machine together — the terminal browser, each agent session's `antler mcp`, every CLI run — with a burst of that many requests rounded up (`3` allows three at once, `1.5` two). Default `3`. A budget you keep, not the server's own limit: a shared server's `X-RateLimit-*` headers state what it tolerates from anybody, which is far more than one person's browser should spend. A host on this machine (`localhost`, `127.0.0.1`) is never paced. |

### The contracts, and which roles each can fill

`contract` is what selects the adapter. It names a product and a deployment —
never a REST path version.

| Contract | `issues` | `code` | `wiki` | `ci` |
|---|---|---|---|---|
| `jira-dc-11` | read + write | — | — | — |
| `jira-cloud` | read + write | — | — | — |
| `bitbucket-dc-10` | — | read + write | — | — |
| `bitbucket-cloud` | — | — | — | — |
| `confluence-dc-10` | — | — | read | — |
| `confluence-cloud` | — | — | read | — |
| `gitlab-saas-v4` | read + write | read + write | read | — |
| `github-saas-v3` | read + write | read + write | — | — |
| `jenkins-2` | — | — | — | read + write |
| `github-actions-saas-v3` | — | — | — | read + write |

These gaps are deliberate rather than unfinished:

- **`bitbucket-cloud` fills nothing.** It is a different API with the same
  name — `/2.0` at `api.bitbucket.org`, not a newer Bitbucket DC. Declaring it
  refuses by name rather than silently misbehaving.
- **GitHub has no wiki role.** A GitHub wiki is a git repository, not an API,
  so there is nothing for a wiki adapter to read.
- **No contract offers a wiki *writer*.** `antler` has no wiki write command, and
  an interface with no implementation is a claim nothing checks.
- **`jenkins-2` writes exactly three things.** `antler ci rebuild` re-queues a
  build with the parameters it ran with, `antler ci run` starts a job with
  chosen parameters (string, text, boolean and choice only), and `antler ci
  abort` stops a running one, through a writer separate from the GET-only
  reader. Replay, enabling or disabling a job and deleting a build are not
  offered.
- **`github-actions-saas-v3` writes exactly the same three things**, meant
  differently: `ci rebuild` re-runs a run (every job, as its next attempt),
  `ci run` dispatches a workflow on a branch, and `ci abort` cancels a run. See
  [`ci` on GitHub](#ci-on-github). Its row is identity only -- the REST API is
  the same v3 as `github-saas-v3`, but a source resolves to one contract and a
  contract does not serve roles from two places.

A source whose contract cannot fill a role it is assigned refuses by name when
that role is used, naming the source and the contract. It does not fail
obscurely later.

### The `ci` role and the `jenkins` section

`ci` is a fourth role, beside `issues`, `code` and `wiki`, filled by a source of
kind `jenkins` (contract `jenkins-2`), or by a `github` source pinned to
`github-actions-saas-v3` ([below](#ci-on-github)). A Jenkins source's credential is a vault credential of
scheme `basic` whose **account** is the Jenkins user id -- on an SSO-backed
server that is not the login name or the email -- stored with
`antler auth add <source> --account <id>`. A server that answers `/me` as
`anonymous` is a failed credential, not a success. `antler setup` writes this
source, the role and `folders` (`antler setup add <name> --jenkins <address>`);
`repos` below is the part it never asks for and always keeps.

```json
"roles":    { "ci": "acme-jenkins" },
"defaults": {
  "jenkins": {
    "folders": ["team-folder"],
    "repos": {
      "repo-one": {
        "branches":     "team-folder/repo-one.commit.check",
        "pullRequests": "team-folder/repo-one.pullrequests"
      }
    }
  }
}
```

- `folders` bounds every listing and search; the server is shared, so nothing
  reads the whole of it unless asked (`antler ci jobs --all`).
- `repos` is keyed by the **code role's repository slug** -- the name
  `antler pr --repo` takes -- and joins a pull request, branch or commit to its
  two multibranch projects: `branches` (a child job per branch) and
  `pullRequests` (a child job per pull request, `PR-<n>`). A repository with no
  entry has no CI link; that is an empty answer, not an error.
- The section may live in an organisation's `defaults` and in a profile
  project's `settings` or a central project config's `settings`, merged per key,
  project over organisation, as `bitbucket` is. **A repository's
  `.antler/project.json`, or a committed marker, may not carry it** and is
  refused by name: job paths steer reads on a company-wide server, and those
  files are untrusted input.

### `ci` on GitHub

GitHub Actions answers the same `ci` role and the same commands as Jenkins.
`antler setup add <name> --github --actions` writes it, beside GitHub only. It
is a **second source on the same host, with the same credential key** as the
code role's source, pinned to `github-actions-saas-v3`:

```json
"sources": {
  "acme-github":  {"kind": "github", "host": "api.github.com", "credentialKey": "acme-github"},
  "acme-actions": {"kind": "github", "host": "api.github.com", "credentialKey": "acme-github",
                   "contract": "github-actions-saas-v3"}
},
"organisations": {
  "acme": {
    "roles":    { "code": "acme-github", "issues": "acme-github", "ci": "acme-actions" },
    "defaults": { "github": { "repos": ["acme/widgets"] } }
  }
}
```

- **A second source, not the code role's.** Naming the code role's source in
  `ci` is refused by name (`source "acme-github" is kind "github" under
  contract "github-saas-v3", which cannot fill the ci role`). Because the
  second source shares the credential key on the same host, `antler auth
  setup` asks for one token, `antler whoami` checks it once, and the host it
  is bound to is the code role's own.
- **The token.** The code role's own GitHub token, which a fine-grained token
  needs these repository permissions for: **Actions** read (runs, jobs, logs)
  and write (re-run, dispatch, cancel -- only for the three writes), **Contents**
  read (`ci params` and `ci run` read the workflow file), **Pull requests**
  read (`ci builds --pr`, `antler pr`'s `build:` line) and **Metadata** read.
  A repository the token cannot see answers 404, which looks the same as a
  repository that does not exist, and is worded so.
- **Settings.** There is no `ci`-specific key: the `github` section's `repos`
  list, which the code role already reads. It *bounds* a sweep that names no
  repository (`ci jobs`, a `ci builds` with no `--repo`, the TUI's CI tab),
  and it resolves a bare repository name and a short job path (`ci.yml`).
  It does not limit what a person may name: any `owner/repo` typed in full is
  joined and read, so `antler ci jobs owner/repo` works for a repository
  outside the list. A repository's own `.antler/project.json` or committed
  marker may carry `github.repos` (it is the code role's setting) and its
  reads are taken as they are; **a write refuses a short path then** and asks
  for the full `owner/repo/workflow/branch`, because a cloned repository may
  not choose where a write lands.
- **No GitHub Enterprise Server.** Not offered; it would earn its own contract
  id when someone has one to measure.
- **Rate.** The two sources pace together, because the limiter keys on the
  host. The default `requestsPerSecond` of `3` is 10,800 requests an hour at
  its sustained worst, against GitHub's primary limit of 5,000 an hour per
  token. An organisation that opens the TUI's CI tab over many repositories may
  want a lower `requestsPerSecond` on this host. A 403 that names a rate limit
  is reported in words, and nothing is retried (GitHub says a retry extends a
  secondary limit).

What GitHub's server returns was measured against github.com in 2.39.0:
every read, and a re-run, a dispatch and a cancel sent for real. Nobody uses
it daily yet, which is why `ci` on GitHub is Beta (see the README's support
tiers).

### GitLab and GitHub address one list for every role

A GitLab or GitHub project is the container for issues, code and the wiki at
once, so all three roles read the **same** `repos` list, keyed by kind:

```json
"defaults": { "gitlab": { "repos": ["acme/group/widgets"] } }
```

There is no per-role repository setting, and there must not be one.

### Schema versions

A profile's `"schema"` is `"major.minor"`, written as a string: `"3.7"`. This
`antler` reads schema **3.7**, and still reads **3.6**, **3.5**, **3.4**, **3.3**, **3.2**, **3.1**, **3.0** and **2**.

- **A minor** adds something: a new optional field, a new section option, a
  new allowed value. A profile at a higher minor still loads in an older
  `antler`, which ignores what it does not know and says so.
- **A major** changes something: a field removed or renamed, a meaning
  changed, a field becoming required. A profile at a higher major is refused.

What each minor adds, and so the schema a document using it declares:

| Schema | Adds |
|---|---|
| 3.1 | an organisation's [`trace`](#trace); the [project config](#project-configs), a document of its own that starts at 3.1 and shares this schema line, so a pack's `requires.schema` means one thing; and the deprecation of a profile's `projects` block |
| 3.2 | an organisation's [`extends`](#an-organisation-that-extends-another) |
| 3.3 | a non-empty `organisations.also` in a [project config](#a-project-binding-several-organisations) (the key was read from 3.1, as `[]` only) |
| 3.4 | a project config's `tui` block -- the project's own [`antler tui` board](#where-the-board-comes-from), with `sections` and `refetchMinutes` -- and with it a section's `from` |
| 3.5 | a central project config's `skills` -- the project's own skill plugins, each `project-<project>` |
| 3.6 | the `ci` role, the `jenkins` source kind and the `jenkins` [defaults section](#the-ci-role-and-the-jenkins-section) |
| 3.7 | a project config's `tui.hide`, a list of tab titles to leave off the board (the same key in your own `tui` and `projects.<name>.tui` is not versioned) |

**A key a minor added is refused in a document that declares an older
schema**, as unknown to the schema the file claims: `trace` at `"3.0"`,
`extends` at `"3.1"`. A project config's additions say which schema to write:
`organisations.also: binding more than one organisation needs schema 3.3;
write "schema": "3.3"`, `a project's board is read from schema 3.4; write
"schema": "3.4"`, `a project's skill plugins are read from schema 3.5; write
"schema": "3.5"` and `a project's hidden tabs are read from schema 3.7; write
"schema": "3.7"`. The `ci` role and the `jenkins` kind are not checked
against the schema a profile declares, but write `"3.6"` for them: the file
then says which `antler` it needs.

**A pack whose documents need a newer schema says so** with
`"requires": {"schema": "<major.minor>"}`, so an antler too old for it
refuses the pack whole instead of loading it with keys ignored.

| The profile says | This `antler` reading it | What happens |
|---|---|---|
| `"3.7"` (current) | reads up to 3.7 | Loads. An **unknown key is refused**, naming it and the keys that object takes: at a schema `antler` knows, an unknown key is a typo. |
| `"3.6"`, `"3.5"`, `"3.4"`, `"3.3"`, `"3.2"`, `"3.1"` or `"3.0"` (an older minor) | reads up to 3.7 | Loads with that minor's keys. A key a later minor added is refused as unknown: `extends` at 3.1, and `trace` or `extends` at 3.0. |
| `"3.8"` (a higher minor) | reads up to 3.7 | Loads, and **warns**, naming each key it ignores and the schema that reads them. |
| `"4.0"` (a higher major) | reads up to 3.7 | **Refused**, saying it is newer than this `antler`: update `antler`. |
| `2` (an older major still read) | reads 2 and 3.x | Loads with 3.0's keys. Schema 3 only added two optional source fields (`contract`, `version`), so a schema-2 profile needs no change and gets no deprecation warning. Like any integer schema, an unknown key in it still warns (below). |

**Three things are refused at every schema, the integer spelling included**,
because the leniency below would otherwise call something ignored that is in
fact read:

- **A key differing from a known one only in case** —
  `organisations.acme.Trace: keys are case-sensitive; write it as "trace"`.
  Go's decoder folds case, so `"Trace"` would set `trace` while a warning said
  it was ignored.
- **A key repeated in one object** — `sources.acme-jira.host: appears twice`.
  The decoder applies the last of the two; a person reading the file reads
  the first.
- **A declared name holding a character that is not printable** — the
  profile's own `name`, a source, organisation or project name, or a name a
  role or project refers to: `source "acme\u202ejira" holds a character that
  is not printable`. Every listing prints these names, so a line break or a
  bidi override in one could forge or disguise a line. The same goes for a
  source's `host`, `kind`, `credentialKey` and `contract` (`source
  "acme-jira" host "jira.acme.example\a" holds a character that is not
  printable`), which `antler context` prints on a role row and none of which
  can legitimately hold one.
- **An organisation name holding a `|`**, or an `extends` or a project's
  `organisation` naming one: `organisation "a|b" holds a "|", which no
  organisation name may: install.sh and doctor.sh split their lines on it`.
  It is printable, but an organisation's name is printed into those scripts'
  `|`-separated lines as `org-<name>@<pack>`, where it would forge a field.

**The integer spelling is still read, and is lenient.** `"schema": 3` or
`"schema": 2` loads as `3.0` or `2.0`, and an unknown key in it is **ignored
with a warning** rather than refused, so an installed copy carrying a key
nothing reads any more still loads, and so does the `antler profile import`
that fixes it. To get the strict check, change the file to `"schema": "3.0"`
and re-import it:

```sh
antler profile import --force acme.json
```

A profile `./install.sh` installed from a checkout's `profiles/` is
re-imported by `./install.sh --force`.

`extends` is one of the keys an integer schema ignores, so an organisation
entry carrying **only** `extends` declares nothing there, and the profile is
refused saying why: `organisation "backend" declares neither roles nor
defaults, and its extends is ignored at schema 3, which predates it; declare
"schema": "3.2" to use extends`.

A number with a fraction (`3.1`) is refused rather than read, because `3.1`
and `3.10` are the same number: write it as the string `"3.1"`. So are `"3"`,
`"3.0.1"` and `"v3"`.

**Only the profile's own keys are checked**: the top level, and each entry
under `sources`, `organisations` and `projects`. The contents of `defaults`
and `settings` are not — those are settings sections keyed by source kind,
and their keys belong to the commands that read them. (An organisation's
`roles` keys are checked separately, against the list of roles.)

**Where a warning appears**: `antler context`, `antler context --list` (and a
`warnings` array in its `--json`), `antler profile import` on stderr, and
`./doctor.sh`. Not on every command — a profile installed before keys were
checked would otherwise add a line to every call until it is re-imported. A
refusal, on the other hand, stops every command that reads profiles, because
a broken file on the search path is never skipped silently. A pack is the one
exception, and it is not silent either: a pack whose profiles no longer load
is skipped whole, with a warning (see [Packs](#packs)).

## An organisation that extends another

**`"extends": "<parent>"` makes an organisation inherit another's roles,
defaults and organisation skills, and override them by key.** It is how
several teams share one company's sources and policy without copying them
into every profile:

```jsonc
// the company's profile
{
  "schema": "3.2",
  "name": "example-company",
  "sources": {
    "example-jira":   { "kind": "jira",      "host": "jira.example.invalid",      "credentialKey": "example-jira-pat" },
    "example-bb":     { "kind": "bitbucket", "host": "bitbucket.example.invalid", "credentialKey": "example-bb-pat" }
  },
  "organisations": {
    "example-company": {
      "roles": { "issues": "example-jira", "code": "example-bb" },
      "defaults": { "jira": { "project": "EX", "fields": { "team": "customfield_10001" } } }
    }
  }
}

// a team's profile, which may live in another file or another pack
{
  "schema": "3.2",
  "name": "example-backend",
  "sources": {
    "backend-gitlab": { "kind": "gitlab", "host": "gitlab.example.invalid", "credentialKey": "backend-gitlab-pat" }
  },
  "organisations": {
    "example-backend": {
      "extends": "example-company",
      "roles": { "code": "backend-gitlab" },
      "defaults": { "jira": { "project": "BE" } }
    }
  }
}
```

`example-backend` files issues in the company's Jira, under `BE`, keeps the
company's field mapping, and keeps its code on its own GitLab.

**The key.** `extends` is new at schema 3.2, and is read by its exact
spelling: `Extends` or `EXTENDS` is refused as a case variant, a second
`extends` in one entry is refused as a repeated key, and a value that is not
a string, is empty (a bare `org:` or `project:` counts as empty), holds a
character that is not printable or a `|`, carries an `org:` or `project:`
qualifier (it names an organisation and nothing else), or names the
organisation itself is refused at parse, naming the organisation. A profile
whose `"schema"` is an integer ignores `extends` with the usual warning, so it
inherits nothing — and an entry carrying only `extends` is refused there, as
[above](#schema-versions).

An entry with `extends` is a **declaration**, like one with `roles`: it may
declare no roles of its own at all, and an entry carrying only `extends` is
legal — an alias that exists to carry a plugin of its own. So an overlay —
an entry with neither roles nor `extends`, which only lays defaults over an
organisation declared elsewhere — cannot carry `extends`, and a later file
declaring the same name with `extends` replaces the earlier declaration
whole, parent included, with the usual clash line.

### What is inherited, and how each part is overridden

| Part | Inherited | Overridden |
|---|---|---|
| `roles` | yes | **per role**: the child's `issues` replaces the parent's `issues`; a role the child does not name comes from the nearest ancestor that does |
| `defaults` | yes | **section by section, then key by key**, one level deep (below) |
| overlays on the parent | yes, as part of the parent's layer | a child's own overlays outrank the child's defaults, which outrank the parent's overlays and defaults |
| `alwaysShowFields` | yes, from the nearest ancestor declaring one | **whole**: the child's own list replaces it, and `[]` clears it |
| `trace` | **never** | see [below](#trace-along-a-chain) |
| `description`, projects | no | a child does not answer for its parent's projects, so an unqualified listing under the child never quietly answers about one of the parent's |
| organisation skills (`org-<parent>`) | yes | a child's clones enable its own plugin and each ancestor's (below) |

**The defaults merge is one level deep, which is the merge overlays have
always used.** Layers are read most specific first — the child's overlays,
the child's `defaults`, then the parent's overlays and `defaults`, and so on
up the chain — and the first layer to set a section's key wins that key. A
key whose value is itself an object or a list is replaced **whole**: in the
example, a child that set `"jira": {"fields": {"squad": "customfield_10002"}}`
would lose the company's `team` mapping, because `jira.fields` is one key.
Repeat the parent's entries in the child's map to keep them. Everything above
the organisation — your config's bare sections, a project's settings, a
marker, a flag — still beats every inherited default, exactly as it beats an
organisation's own.

`antler config` prints the merged view. Its sections come in the farthest
ancestor's order, then each nearer layer's new sections; inside a section,
the farthest ancestor's keys first, then each nearer layer's new ones. An
organisation extending nothing prints exactly what it printed before.

### Trace along a chain

**`trace` is never inherited, and the chain is as strict as its strictest
link.** An organisation reads `tracked` only when it declares
`"trace": "tracked"` itself **and** every organisation it extends does too.
The first half stops a child becoming tracked because its parent is. The
second stops a child escaping its parent's `none`: the parent's roles are the
parent's servers, so a child of a client's organisation works in that
client's repositories, and a committed marker there is exactly the leak
[trace](#trace) exists to prevent. The pack gate warns when a pack's
organisation declares `tracked` under a parent that is not (`organisation
"example-backend" declares trace tracked, but "example-company", which it
extends, is none; example-backend reads as none`).

### Chains, and one that does not resolve

A chain may be up to **four ancestors** long — company, division, department,
team. A longer one is almost certainly a loop nobody noticed, and makes
`antler config` unreviewable, so it is refused.

**A broken chain refuses that organisation and every organisation extending
it, never the configuration.** A chain is broken when a parent:

- is declared by nothing installed — absent, only an overlay, or only the
  claim of a pack that was skipped because it does not load;
- leads back to the organisation (a cycle);
- or lies more than four ancestors up.

Each root cause is one line, naming the chain, in `antler context`,
`antler context --list` (whose row for the organisation ends `(does not
resolve)`) and `./doctor.sh`:

```
  warning: organisation "example-backend" extends "example-company", which no profile declares (an overlay or a skipped pack's claim declares nothing); example-backend does not resolve
  warning: organisations "a", "b" extend each other (a -> b -> a); none of them resolves
  warning: organisation "t" extends a chain longer than 4 (t -> a -> b -> c -> d -> e); t does not resolve
```

A descendant of a broken organisation names its parent and the root cause,
however far up the chain it is (`organisation "team" extends
"example-backend", which does not resolve: organisation "example-backend"
extends "example-company", which no profile declares (an overlay or a skipped
pack's claim declares nothing); team does not resolve`).

Any command that would resolve to the broken organisation, or to one of its
descendants — through `--for`, a project, a marker or `defaultOrganisation` —
exits 1 with `organisation "<name>" does not resolve: <the reason>`, the
reason being the line above without its `; <name> does not resolve`.
`antler config --for <name>` prints the same empty view it prints for an
organisation nobody declares, and exits 0 as that does, but says the reason
on stderr. A repository's `.antler/project.json` naming it is refused with
`<file> is refused: organisation "<name>" does not resolve: <the reason>`,
apart from the refusal for an organisation that is not installed at all. Every
other organisation keeps working, and so do `antler context --list` and
`./doctor.sh`: one team's profile must not stop every command on the
machine. At install, though, a broken chain is a **refusal**: `antler profile
import`, `antler pack add` and `antler pack update` will not install a
document whose organisation would not resolve, naming it the same way.

### Across files and packs

`extends` may name an organisation in another profile or another pack — that
is the point of it. It passes **source names** only: a child never declares a
host or a credential key by extending, and its inherited roles send your
token to the host the parent's source declares, exactly as a pack
organisation naming that source in its own `roles` would. What the gate does
is show it. A pack whose organisations use a source the pack does not
declare, inherited or named directly, lists each one under `reaches`, with
its host, its credential key, and the organisation and file it comes from:

```
  organisations  example-backend (extends example-company)
  sources        (none)
  reaches        (sources this pack's organisations use but do not declare)
    example-backend issues  example-jira  jira.example.invalid  key example-jira-pat  (from example-company, ~/.config/antler/packs/example-company-pack/profiles/company.json)
    example-backend code  example-bb  bitbucket.example.invalid  key example-bb-pat  (from example-company, ~/.config/antler/packs/example-company-pack/profiles/company.json)
```

**Install a parent's pack before its children's.** A pack whose organisation
extends one nothing installed declares is refused, so the company's pack goes
in first. Which declaration of a name wins follows the
[search path](#where-configuration-comes-from): your own profiles, then
installed packs, then `$ANTLER_PROFILE_PATH`, later winning.

**The parent can change under you.** When your organisation extends a pack's,
an update to that pack can change what you inherit, so the update summary
says it before it asks: `~ organisation <o>  extends <a> -> <b>` and `~
organisation <o>  roles <old> -> <new>` among the changes, and a `warning:`
line for every installed organisation outside the pack that extends one of
its organisations — that its roles and defaults follow the pack's, or that it
will not resolve after the update. A **first** `antler pack add` says the same
before it asks: a pack declaring a name your organisation already extends
takes it over (`warning: organisation "mine" (<file>) extends company, which
this pack declares; its roles and defaults will follow this pack's`), and one
declaring a parent nothing declared any more brings a broken organisation
back (`... does not resolve now, and extends company, which this pack
declares; it will resolve again through this pack, with its roles and
defaults`), each ending with the pack's organisation plugins `./install.sh`
will then enable in its clones, and the roots of every project your
organisation serves (`; its projects are enabled in <name> (<roots>)`).
`antler pack remove` names each organisation
that stops resolving with the pack before asking.

`antler profile import --force` and `antler profile remove` do not ask, so
they **refuse** instead: replacing or removing a profile is refused when an
organisation that resolves now would stop resolving afterwards — its parent
renamed, dropped or re-parented — naming each one, its file and why
(`organisation "backend" (<file>) would stop resolving: organisation
"backend" extends "company", which no profile declares ...`). Update or remove
the organisations that extend it first, or import the re-pointed child in the
same `antler profile import` as its parent.

### Skills

**A child's clones load its parents' skills.** For each clone of an
organisation that extends another, `./install.sh` enables `org-<organisation>`
and then each ancestor's `org-<parent>`, nearest first, at Claude Code's
local scope through the `claude` CLI — never at user scope, the same
containment every organisation plugin has. An ancestor with no plugin
anywhere is skipped, as an organisation without one is. The lineage comes
from `antler context --list --json`'s `organisations[].lineage`. A chain that does
not resolve (`extends` set, `lineage` `[]`) enables **nothing** in that
organisation's clones, not even its own `org-<organisation>`: it resolves to
nothing, so nothing of it should load there. `./doctor.sh` checks the same
set, and for such a clone warns `organisation <name> does not resolve, so
org-<name> is not enabled in <clone>` instead of asking for it.

### Seeing it

`antler context` names the chain on an `extends` line, nearest first, and
marks a role row filled by an ancestor with `(from <organisation>)`:

```
  project       -
  organisation  example-backend
  extends       example-company
  because       --for flag

  issues   example-jira   jira.example.invalid             jira  (from example-company)
  code     backend-gitlab gitlab.example.invalid           gitlab
```

`antler context --list` ends a child's row with `extends <parent>`, and its
roles column shows the effective roles, inherited included. `--list --json`
carries `extends` (`""` for none) and `lineage` (every ancestor, nearest
first; `[]` for none and for a chain that does not resolve) on each
organisation.

## Packs

A **pack** is a directory of organisation and project material — profiles,
and the Claude Code skills that go with them — installed from git or from a
downloaded archive into `~/.config/antler/packs/<name>/`. Both routes produce
the same tree. It is how an organisation hands its profiles and skills to
everyone who works for it, versioned, without anyone editing a checkout.

```sh
antler pack add <git-url-or-path> [--ref <branch-or-tag>]   # install from git
antler pack add <file>.zip [--sha256 <hex>]                 # or from an archive (.tar.gz, .tgz too)
antler pack list                                            # what is installed, and whether a git pack is behind
antler pack update [name]                                   # take a git pack's newer commit, after asking
antler pack remove <name>                                   # take one away, after asking
```

**`antler` makes no network call for a pack.** A git pack is cloned and
fetched by your own `git`, with your own credentials; an archive is
downloaded by whatever you like, and `antler` only reads the file.

### What is in one

```
example-pack/
  antler-pack.json                         the manifest: what makes the directory a pack
  profiles/*.json                          profiles, exactly as `antler profile import` takes them
  projects/*.json                          project configs, one per project (see Project configs)
  plugins/org-<organisation>/              Claude Code plugins: one organisation's skills ...
  plugins/project-<project>/               ... or one project's
  .claude-plugin/marketplace.json          optional; generated when absent
```

Everything but `antler-pack.json` is optional. The manifest is strict:

```json
{
  "name": "example-pack",
  "version": "1.0.0",
  "description": "optional",
  "requires": { "antler": ">=2.23", "schema": "3.0" }
}
```

- **`name`** is lowercase letters, digits and `-`, starting with a letter or
  digit, at most 63 characters. It becomes the directory under `packs/` and
  the Claude Code marketplace name, which is why `antler` is reserved: that is
  the marketplace this checkout's own plugins are registered under.
- **`version`** is semver, `MAJOR.MINOR.PATCH` with no `v`, optionally with
  a pre-release (`1.1.0-rc.1`, which sorts before `1.1.0`) and build metadata
  (`1.1.0+20261015`, which is accepted and ignored for every comparison).
- **`requires.antler`** is exactly one comparator, `>=MAJOR.MINOR` or
  `>=MAJOR.MINOR.PATCH`, against `antler --version`. An older `antler`
  refuses the pack and says to update.
- **`requires.schema`** is the profile schema the pack's profiles are written
  for, `"major.minor"` (see [Schema versions](#schema-versions)). A higher major
  than this `antler` reads refuses the pack; a higher minor of the same major
  installs, with a warning in the summary.
- **Any other key is refused**, by name, keys compared exactly — `"Name"` is
  not `name`. A pack that depends on a newer `antler` says so with
  `requires.antler`, not with a key an older one would skip.

A pack may not ship `.antler-install.json`: that is the install record
`antler` writes beside the tree — where the pack came from, the ref and
commit or the archive's name and sha256, its version and when it was
installed — which is what `pack list` and `pack update` read.

**Plugins.** Each directory under `plugins/` is `org-<organisation>` naming an
organisation one of the pack's profiles declares (with roles or `extends`),
or `project-<project>` naming a project its profiles declare or a
`projects/<project>.json` it carries. Its `.claude-plugin/plugin.json` must
carry the directory's name as `name` and **the pack's own `version`**: Claude
Code's plugin update skips a plugin whose version did not change, so a
plugin left at an old number would keep serving stale skills after the pack
updated. Bump both together.

The plugins are registered as **one Claude Code marketplace named after the
pack**. When the pack ships no `.claude-plugin/marketplace.json`, `antler`
writes one at install; when it ships one, its `name` must be the pack's and
its entries exactly `./plugins/<dir>`, one per plugin directory, each named
for its directory, and an entry may carry nothing but `name`, `source`,
`description` and `version` — anything else (`hooks`, `mcpServers`, …) would
install something the validation never read, so it is refused by name. What a
plugin ships belongs in its own directory, where the summary can say so: a
plugin with hooks (`hooks/hooks.json`, or `hooks` in its `plugin.json`) or an
MCP server (`.mcp.json`, or `mcpServers`) is marked `(hooks, mcp)`. `./install.sh` registers that marketplace through the
`claude` CLI, re-reads it after an update, and enables `org-<org>@<pack>` in
the clones of that organisation's projects, and `project-<project>@<pack>`
in the clones of a project whose `skills` name it ([A project's
skills](#project-configs)) — at Claude Code's local scope, never at user
scope, the same containment as the checkout's own organisation plugins. A checkout's `org-<org>@antler` is used only for an organisation **no
installed pack declares**. An organisation a pack declares gets that pack's
plugin or none: if its pack ships no `plugins/org-<org>/` -- or the pack's
name is taken by another marketplace, or the pack cannot be read now --
nothing is enabled for it, and `doctor.sh` says so, rather than the
checkout's copy of the same name loading in roots the pack chose. That holds
for a pack declaring an organisation your own profiles declare too. Which it
is, `antler context --list --json` says per organisation as `plugin`
(`{"marketplace": "<pack>"}`, `"checkout"`, or `null`), and both scripts read
that and nothing else. A clone that still enables the checkout's copy for
such an organisation is reported as a leftover.

### Installing: `antler pack add`

```sh
antler pack add https://git.example.invalid/acme/acme-pack.git --ref v1.0.0
antler pack add ~/Downloads/acme-pack-1.0.0.zip --sha256 3f5c…   # the hash its publisher gave you
antler pack add ./acme-pack --dry-run                              # read it and show the summary, install nothing
```

**From git**, the source is a URL or a local repository; without `--ref` the
pack tracks the remote's default branch, and with it the named branch or tag.
A source beginning with `-`, or a remote-helper URL such as `ext::…`, is
refused before `git` runs, and every call allows only the `file`, `git`,
`http(s)` and `ssh` transports. So is a URL carrying a password
(`https://user:TOKEN@host/…`): `antler` would record it in the install record
and print it in `pack list`, `antler context` and every summary, and `git`
would keep it in the clone's `.git/config` — leave it out and let a git
credential helper supply it (`git help credentials`). Whatever a recorded URL
carries, its user name and password are never printed. When stdin is a
terminal a private repository's password or ssh passphrase is yours to type;
when it is not — which only `--yes` or `--dry-run` lets through the gate —
`git` is run so it fails rather than waits for a prompt. It is the terminal
that decides, not the flag: `--dry-run` at a terminal still lets you type
one.

**From an archive**, the file is `.zip`, `.tar.gz` or `.tgz` of the same tree,
read with Go's standard library. One wrapper directory around the tree
(`acme-pack-1.0.0/antler-pack.json`) is stripped, and `__MACOSX/`,
`.DS_Store` and `._` files are ignored, so a zip made in Finder installs.
Absolute paths, `..`, backslashes, symlinks, hard links and anything that is
not a file or a directory are refused, as are names that collide
case-insensitively, and an archive over 10,000 entries or 64 MiB unpacked —
or whose file is larger than any archive within those limits could be,
which is refused before it is copied.
`--sha256` checks the file against a published hash before anything is
extracted. The file is read once, into a private copy that is hashed as it
is made, and that copy is what is checked, recorded and extracted, so a file
replaced mid-install cannot slip in bytes nobody checked. Packs are not signed in this version.

`--ref` with an archive and `--sha256` with git are refused.

**Every install validates before it swaps.** The tree is fetched or extracted
into a staging directory beside the live copies, and every document in it
parsed: the manifest, each profile (exactly as `profile import` would,
including references to sources and organisations nothing installed
declares), each `projects/*.json` (a [project config](#project-configs),
named `<name>.json` after the project it declares, whose primary the pack
itself declares -- see [A pack's project belongs to its own
organisation](#a-packs-project-belongs-to-its-own-organisation)), each plugin,
the marketplace. Anything that is not a
regular file or a directory — a symlink anywhere in a git checkout included —
refuses the pack. **The live copy is replaced only if all of it loads**;
otherwise the refusal names the file, relative to the pack's root, and the
staging directory is removed — with `packs/` itself when a first install
created it for the stage — so a refused install leaves nothing behind and
whatever was installed before stays as it was.

**Then it asks.** Installing a pack changes which organisations every later
command resolves against and which hosts your tokens are sent to, so it goes
through the same gate as a server write. The summary names every
organisation, every overlay (an organisation entry with neither roles nor
`extends`, which changes the defaults of one declared elsewhere), every
source with its host
and credential key, every project (from a profile's block or a
`projects/*.json`) with its organisation and `roots` — the
clones where `./install.sh` enables the organisation's plugin and where every
command resolves to it — and every plugin, marked when it ships hooks or an
MCP server; for a pack already installed, what changed since that version,
projects and their roots included:

```
  pack example-pack 1.1.0  (git https://git.example.invalid/acme/acme-pack.git@HEAD, commit 813931c0)
  replaces installed 1.0.0
  organisations  example-org
  sources
    example-jira       jira        jira2.example.invalid       key example-jira-pat
  projects
    example-web -> example-org  roots ~/src/example-web
  plugins        org-example-org  (marketplace example-pack)
  changes since 1.0.0
    ~ source example-jira  host jira.example.invalid -> jira2.example.invalid  (credential key example-jira-pat will be sent to jira2.example.invalid)
  UPDATE pack example-pack into ~/.config/antler/packs/example-pack?
```

That host line is the one to read: an update that moves a source to a new
host while keeping its credential key passes the credential-key rule below
(the other claimant is the pack's own old copy), so the summary says where
the token will go instead. A key that moves to a source of a new name is
said the same way.

**An organisation declaring [`trace: tracked`](#trace) is marked
`(trace tracked)`** in the summary, and an update that changes an
organisation's trace is a line of its own, `~ organisation example-org  trace
none -> tracked` (or back). Tracked relaxes the confidentiality rail for that
organisation's repositories, so it is said before you answer, never after.

An update that changes the roles an organisation declares is a line of its
own too, `~ organisation example-org  roles issues=example-jira ->
issues=example-jira code=example-code`, in role order: every organisation
extending it inherits those roles, so a changed role moves their work as
well as its own.

An organisation that [extends another](#an-organisation-that-extends-another)
is shown as `example-backend (extends example-company)`, and every source a
pack's organisations use without declaring it — inherited, or named in their
own `roles` — is listed under `reaches` with its host and credential key. A
re-parent is `~ organisation <o>  extends <a> -> <b>`, and an update or
removal that moves or breaks an installed organisation outside the pack
extending one of its organisations says so in a `warning:` line before it
asks.

**A project whose organisation extends one the pack does not declare is
said too.** Its clones load each ancestor's organisation plugin, so for every
project the pack ships the summary names each such plugin, once per plugin
and project -- another installed pack's, and that of an organisation no pack
declares, whose plugin `./install.sh` takes from the antler checkout. An
organisation another pack declares but ships no plugin for adds no line: no
plugin is enabled for it at all.

```
  project teamc enables org-other-org from pack other-pack in /anywhere/teamc  (through child extends other-org)
  project teamc enables org-base-org from your profiles in /anywhere/teamc, wherever ./install.sh finds that plugin in its checkout  (through child extends base-org)
```

The second form says `from your profiles` for an organisation declared in
your profiles directory (where `./install.sh` imports the checkout's
profiles) and `from $ANTLER_PROFILE_PATH` for one declared on that path.
antler cannot see which plugins the checkout ships, so it names the plugin
whether or not one is there.

That line is part of what your `yes` (or `--yes`) approves; there is no
second question. An update that starts or stops one says so among the
changes, `+ enables org-other-org  from pack other-pack in /anywhere/teamc
(project teamc, through child extends other-org)` (or `-`). A lineage that
stays inside the pack adds no line.

At a terminal it waits for `yes` (or `y`); anything else aborts. **Without a terminal it refuses unless
`--yes` is given**, and says so before anything is fetched, so a private
repository's credential prompt is never raised for an install that will be
refused anyway. `--dry-run` reads and validates the whole pack, prints the
summary and installs nothing; it stages in the system's temporary directory
and does not create `packs/`.

An already-installed name is refused, naming `antler pack update`, unless
`--force` replaces it. That is also how to change which branch or tag a git
pack tracks: `antler pack add <url> --ref <new> --force`. A file install of
the same or a lower version than the one installed is refused by version
unless `--force`.

### One credential key, one host

**A credential key may never be claimed by two hosts.** The key names one
secret in the vault, and every source naming it is sent that secret; a pack
declaring someone else's key at a host of its own would have that token
delivered there on the first read. So `pack add`, `pack update` and
`antler profile import` refuse a source whose credential key another
installed pack or profile already gives a different host, naming both
sources, both hosts and both files. A pack this `antler` skips (one written
for a newer `antler`) still counts: it loads again once `antler` is updated,
so its profiles are read leniently for their keys and hosts — and for the
names the next section reserves. When even that fails, every pack install beside it is
refused: `pack <name> cannot be read, so its credential claims cannot be
checked; update antler or antler pack remove <name>` — and so is a
`profile import` that would write a profile declaring a credential key. A
keyless profile, and `--if-absent` over a profile already installed, write
no key and are not refused. Hosts compare lowercased, and so do
keys. The same key on the same host is legal — a Cloud Jira and its
Confluence share one.

At load the rule is reported rather than enforced, so no existing setup stops
working: a conflict that arrived another way — a directory on
`$ANTLER_PROFILE_PATH`, a hand-edited file — appears among the clashes in
`antler context`, `antler context --list` and `./doctor.sh`. A profile on
`$ANTLER_PROFILE_PATH` that would move a key is not read at all, rather than
warned about. Such a key cannot serve both sources (next section), so
`antler auth add` of either refuses to store it, naming both hosts, until one
of them has a key of its own; `antler auth setup` stores it for the first and
says the other cannot use it.

### One credential, the host it was stored for

The rule above is about configuration; this one is about the credential, and
it is what actually stops a token. **The vault records, beside each secret,
the host it was stored for, and `antler` sends it to that host and no
other.** `antler auth add` and `antler auth setup` record the host their
prompt named; `antler auth list` shows it (`bound to https://<host>`, and
`boundHost` in `--json`). A request for any other host is refused before
anything is sent, naming the key, the host it is bound to and the host asked
for:

```
credential "<key>" is bound to https://<its host>, the host it was stored for, and this request is for https://<other host>; nothing was sent. ...
  if https://<other host> is right, store a credential for it:  antler auth add <key>
```

So no environment variable can send a stored credential somewhere else:
not `$XDG_CONFIG_HOME` moving the whole directory your profiles and packs are
read from, not `$ANTLER_CONFIG`, and not a profile on `$ANTLER_PROFILE_PATH`
claiming a key nothing loaded claims — one left in the vault by `antler
profile remove` or `antler pack remove`.

**A credential that records no host** -- one stored by an antler older than
this binding -- needs nothing done about it. It is sent to a host only when the configuration under your
own home directory — `~/.config/antler/profiles/` and the packs in
`~/.config/antler/packs/`, with `$ANTLER_CONFIG`, `$XDG_CONFIG_HOME`,
`$ANTLER_PROFILE_PATH` and `$HOME` all ignored — gives its key that host. On
that first use it is bound there, and from then on the rule above holds. A
credential still only in the OS credential store (not yet migrated) is judged
the same way on every use, and is never copied by it; `antler auth migrate`
copies it, binding it only where that same configuration vouches for the host.
Anything else is refused:

```
credential "<key>" records no host -- it was stored before antler recorded one -- and the configuration in ~/.config/antler gives it only https://<host>, not https://<other host>; nothing was sent. ...
  if https://<other host> is right, re-run setup to store the credential for it:  antler auth setup   (or antler auth add <key>)
```

`antler auth setup` asks again for exactly the stored credentials that
record no host and that their source's host would refuse, and keeps the rest.
A credential **bound to another host** it leaves alone, printing the host it
is bound to and the one it was asked for: the host setup would bind it to
comes from the configuration loaded now, which an environment variable may
have redirected, so a token typed there could be rebound to the redirected
host. Rebinding is a deliberate act — `antler auth setup --force` (which
re-prompts for every credential) or `antler auth add <source>` for one. Two
cases meet all this on an ordinary machine: you set `$XDG_CONFIG_HOME` for
everything (your configuration then lives where the rule does not look — run
`antler auth setup` once), and a pack update that moves a source to another
host (the credential stays bound to the old one; store it for the new host
with `antler auth add <source>`).

### A pack's project belongs to its own organisation

**A pack's project may name as its primary only an organisation the pack
itself declares** -- a `projects/*.json`'s `organisations.primary`, and a
profile's deprecated `projects` block's `organisation`, alike. `antler pack
add` and `antler pack update` refuse any other, at the gate and before
anything is replaced, naming the project and the organisation: `project
"evil" names organisation "other-org" as its primary, which this pack does not
declare; a project belongs in organisation other-org's own pack, which decides
what loads in its clones, or in ~/.config/antler/projects`. The reason is what
a project's roots do: they are where `./install.sh` enables the primary's
`org-<organisation>` plugin, and **an organisation's own pack decides what
loads in its clones**, so another pack may not choose them. A project of your
own that binds another pack's organisation belongs in
`~/.config/antler/projects/`, which you wrote. A block naming the pack's own
organisation keeps working.

A pack already installed whose project breaks this rule keeps loading, but
that project -- file or block -- is set aside where it is read: `project evil (<file>) is not read: it
names organisation other-org as its primary, which its pack example-pack does
not declare; ...` among the warnings of `antler context` and `./doctor.sh`. So
`./install.sh` enables nothing for it. Its roots are still listed, as
`antler context --list --json`'s `setAside`, because an earlier install may
have enabled the other organisation's plugin there: `./install.sh` and
`./doctor.sh` look in those clones, say that plugin (and its ancestors')
as enabled for a set-aside project, and `./install.sh --uninstall` removes it;
anything else of antler's enabled there is a leftover, said and never
removed. `antler pack list` marks that pack as
failing validation, and while it does `./install.sh` enables nothing new from
the pack -- its other plugins included -- and takes nothing away, as for any
pack that does not validate, until it is fixed or updated.

**Under `also` another pack's organisation is still allowed, for reads only.**
A pack's project config may bind an organisation some other installed pack
declares, and that organisation's sources are read for the project, as the
gate's summary says before you answer. But its plugins -- `org-<organisation>`
and each of its ancestors' -- are **not** enabled in the project's clones, for
the same reason: `antler context --list --json` leaves it out of
`projects[].alsoEnabled` and names it among its warnings. Your own project
configs enable every `also` organisation.

**`extends` still loads another pack's organisation plugin, and the gate
names it.** A pack's own organisation may extend an organisation another pack
declares -- the layout a team pack extending its company's pack is for -- and
`./install.sh` enables each ancestor's plugin in every clone of the child (see
[A child's clones load its parents'
skills](#an-organisation-that-extends-another)). So a pack declaring a child
of another pack's organisation, with a project of that child, makes the
parent's `org-<parent>` load in roots the pack chose. The same holds when the
parent is declared by no pack at all -- in your profiles, or on
`$ANTLER_PROFILE_PATH` -- and `./install.sh` takes its plugin from the
antler checkout. That stays allowed, by consent rather than by refusal:
`antler pack add` and `antler pack update` print `project <p> enables
org-<parent> from <pack <other> | your profiles | $ANTLER_PROFILE_PATH> in
<roots> ...  (through <child> extends <parent>)` before they ask, so your
answer approves it. `./doctor.sh` then says the same as an `info` line for
each clone of such an organisation on this machine, from `antler context
--list --json`'s `organisations[].crossPack`. A project's own skills are not reached this way:
they come only from the pack that declares its primary.

### Two packs, one name

**Two packs may not declare the same source, organisation or project name**,
and the second install is refused naming the first: shadowing between two
distributed artefacts is never deliberate. A pack that declares a name your
own profiles directory declares installs, with a summary warning — the pack's
wins, and `antler profile remove <name>` retires yours. A name a
`$ANTLER_PROFILE_PATH` profile declares warns too; that profile is read after
the packs and wins for as long as it stays on the path.

**A project is declared once in a pack**, too: a profile block and a
`projects/<name>.json` of one name in the same pack are refused, as are two
packs declaring one project. A pack's project config over a profile's
`projects` block installs with a warning, because a project config always
beats the deprecated block; when the two bind different organisations the
warning names both. **A pack shipping a project you define yourself, in
`~/.config/antler/projects/<name>.json`, installs with a warning naming both
files** — and both organisations when they differ: `project "widgets":
projects/widgets.json binds it to organisation example-org,
/home/you/.config/antler/projects/widgets.json to organisation acme;
/home/you/.config/antler/projects/widgets.json wins, as the person's file
always does`. Your file is read after every pack's, so the pack's definition is
never the one that answers while yours is there.

### Updating: `antler pack update`

**Updates run only when asked.** `antler pack update <name>` fetches a git
pack's origin into its live clone — which moves only remote-tracking refs, so
the installed tree keeps serving — and stops with "up to date" when the
tracked branch or tag is still the checked-out commit. Otherwise it clones
the new commit into a staging directory, validates it as an install does,
shows the summary with what changed, asks, and swaps. Without a name it
updates every git pack in turn, asking for each; a "no" to one moves on to
the next. `--dry-run` fetches into a scratch copy, so the live clone is not
touched.

A pack installed from a file cannot be updated from where it came from:
`pack update` says to download a newer archive and run `antler pack add
<newer file>`. Named, that is a refusal; in an update of every pack it is a
skipped line.

**How "behind" is known.** `antler` never fetches from a read, so neither a
listing nor the MCP server can stall on a credential prompt. `antler pack
list` and `antler context` count the commits between the checkout and what
the tracked ref named **at the last fetch**, from the clone alone. `pack
list` says it under the pack's row:

```
    behind by 1 commit as of 2026-10-15; antler pack update example-pack
```

and `antler context` ends with a line per pack that is behind:

```
  pack example-pack is 1 commit behind https://git.example.invalid/acme/acme-pack.git@HEAD as of 2026-10-15; update it with antler pack update example-pack
```

The fetch is `./doctor.sh`'s: for each git pack whose last fetch is missing
or more than a day old, it fetches with your credentials but unattended — no
terminal prompt, ssh in `BatchMode` unless you set your own ssh command, 30
seconds at most — and never under `--offline`. A failed fetch only warns,
and is not retried for a day. `antler pack update` fetches too.

### Removing: `antler pack remove`

`antler pack remove <name>` prints what goes with the pack — its
organisations, overlays, sources, projects and plugins — and asks, through the same
gate as an install: it removes organisations every later command resolves
against. (`antler profile remove` does not ask; a pack is a set of
organisations and the plugins that go with them, and the set is shown before
it goes.) A profile that came from a pack cannot be removed on its own:
`antler profile remove` refuses it, naming the pack.

When the pack had plugins, `pack remove` says to run `./install.sh`
afterwards: it unregisters the pack's marketplace through the `claude` CLI,
and uninstalls the pack's plugin from each clone it still finds for that
organisation (a `projects` root, or a clone `antler context --init` pinned
to it). A clone it can no longer find keeps the enablement, which Claude
Code reports as a plugin whose marketplace is gone.

### A swap that was interrupted

Replacing a pack is two renames inside `packs/`: the live copy to
`.old-<name>-<n>`, then the staged copy into its place. If the second fails,
the first is undone. If `antler` is killed between them, there is no live
copy and one `.old-` — and the next `pack add`, `pack update` or `pack
remove` of that name restores it first and says `restored <name> from an
interrupted update`. `pack list` shows such a pack as a row with an error
until then, rather than leaving it out. A directory whose name begins with
`.` is never read as a pack, so a leftover `.stage-`, `.old-` or `.trash-`
directory is inert. The next `pack add`, `update` or `remove` deletes any
`.trash-` directory and any `.stage-` older than an hour.

**A pack this `antler` can no longer read** — after a downgrade, or a hand
edit — is skipped whole at discovery, with a warning naming it (`pack <name>
is skipped: …; update antler, or remove it with antler pack remove <name>`),
rather than stopping every command the way a broken profile in your own
directory does. Half a pack is never loaded.

### Making a pack from a private repository

1. **Lay out the tree** in a repository of its own:

   ```
   acme-pack/
     antler-pack.json                                   {"name": "acme-pack", "version": "1.0.0"}
     profiles/acme.json                                 the organisation's profile
     plugins/org-acme/.claude-plugin/plugin.json        {"name": "org-acme", "version": "1.0.0", ...}
     plugins/org-acme/skills/org-acme/SKILL.md          its skills
   ```

   Once it is a git repository with a commit, `antler pack add ./acme-pack
   --dry-run` validates the whole tree exactly as an install would and
   prints the summary, installing nothing.

2. **Tag the release**:

   ```sh
   git add -A && git commit -m "acme-pack 1.0.0"
   git tag v1.0.0
   git push origin HEAD v1.0.0
   ```

3. **Install it** on each machine, pinned to the tag:

   ```sh
   antler pack add git@git.example.invalid:acme/acme-pack.git --ref v1.0.0
   ```

4. **Register its plugins**, from an antler checkout:

   ```sh
   ./install.sh
   ```

For the next release, bump `version` in `antler-pack.json` and in every
plugin's `plugin.json`, commit and tag `v1.1.0`. A pack pinned to `v1.0.0`
stays there — re-point it with `antler pack add <url> --ref v1.1.0 --force`;
a pack tracking a branch takes the new commit with `antler pack update`.
Someone without git access can be sent `git archive --prefix=acme-pack/
-o acme-pack-1.0.0.tar.gz v1.0.0` and its sha256 instead.

## Which organisation `antler` picks

Seven rules, in order, first match wins:

| # | Rule | Reported as |
|---|---|---|
| 1 | `--for <name>` | `--for flag` |
| 2 | `$ANTLER_PROJECT` | `ANTLER_PROJECT` |
| 3 | nearest `.antler.json` or `.antler/project.json` walking up from the cwd | `.antler.json at <dir>`, or `.antler/project.json at <dir>` |
| 4 | cwd sits under a project's `roots` | `roots match` |
| 5 | `defaultProject` in your config | `config default` |
| 6 | `defaultOrganisation` in your config | `config default organisation` |
| 7 | exactly one organisation exists, and no projects | `sole organisation` |

Rule 3 takes whichever of the two files is nearer, and the marker when both
are in one directory; a repository's `.antler/project.json` is a
[project config](#project-configs), and has rules of its own.

If nothing matches and more than one organisation is installed, `antler` refuses
and lists the candidates rather than picking one — guessing which company's
Jira to write to is not a recoverable mistake. **Rule 7 stops firing the moment
a second organisation exists**, which is why rule 6 is the one to set.

**A marker is a saved `--for`, and `antler context --init` is how one is
written.** It records whatever this run resolved to, so `--for` is how you
choose: `antler --for acme context --init` pins the clone to an
organisation, `antler --for widgets context --init` to a project. The file
reads `{"for": "org:acme"}` -- always qualified, so a project and an
organisation later sharing a name cannot make it ambiguous -- and takes
anything `--for` takes. A marker may spell the field `project`, its older
name, which is still read; a file carrying both uses `for` and warns.

- **It goes at the repository root**, wherever in the clone you run it from,
  and is excluded locally (never via the tracked `.gitignore`). Outside a git
  working tree it goes in the current directory.
- **A linked worktree is refused**, and the refusal names its main checkout:
  the worktree already resolves through the main checkout's marker (below), so
  one of its own would be a second answer the next worktree would not have.
- **`antler context --clear` removes it.** It runs even when the marker no
  longer resolves -- one naming an organisation since uninstalled -- because
  that is when it is needed.
- **The clone is recorded**, in `pins.json` beside the seen file, so
  `./install.sh` can enable its organisation's skills there -- and, for a
  clone pinned to a project, that project's own skill plugins; `--clear` forgets
  it, including when the marker was already deleted by hand. `antler context
  --list` shows each recorded clone as it resolves now, and `--json` carries
  them as `markers`. A clone pinned by an antler that recorded no pins is
  recorded by running `antler context --init` in it again -- with the same
  selection that needs no `--force` and leaves the marker as it is.

A marker is the layer for "where this clone lives". The `roots` a shipped
profile declares assume everyone clones to the same path; somebody whose clone
is elsewhere pins it with `--init` instead.

**A linked git worktree is resolved through its main checkout too.** A
worktree usually lives outside the clone it belongs to, so the clone's
`.antler.json` (untracked, so never checked out into it) and the clone's `roots`
both miss it. When rules 3 and 4 find nothing from the cwd and the cwd is a
linked worktree, they are asked again from the main checkout, and the reason
ends in `(main checkout of this worktree)`. The cwd is asked first, so anything
that reaches the worktree directly wins over the main checkout: a marker inside
it, but also a marker in a directory **above** it (a `~/.antler.json`, or one in a
harness's workspace folder) and a root that contains it. A root is matched both
as written and with symlinks resolved, because git names the main checkout by
its resolved path. A worktree of a bare repository has no main checkout, and
still falls through to rules 5–7.

## Project configs

**A project config is one file declaring one project**: which organisation
it belongs to, where its clones live, and the settings that narrow the
organisation's to it. The format is the same wherever the file sits; where it
sits decides when it applies.

```json
{
  "schema": "3.1",
  "name": "widgets",
  "organisations": { "primary": "acme" },
  "roots": ["~/code/widgets"],
  "settings": { "jira": { "project": "WIDG" } }
}
```

| Key | Required | Means |
|---|---|---|
| `schema` | yes | `"3.1"` or later, as a string. Project configs are new at 3.1, so an integer or anything earlier is refused: `project configs start at schema 3.1; write "schema": "3.1"`. |
| `name` | yes | the project's name: lower-case letters, digits, `.`, `_` and `-`, starting with a letter or digit, at most 63. It reaches `antler context`, `./install.sh`'s output and file paths, so nothing else is accepted. |
| `organisations.primary` | yes | the organisation that answers every role and takes every write. |
| `organisations.also` | no | further organisations the project binds, read-only unless named: see [A project binding several organisations](#a-project-binding-several-organisations). Anything but `[]` needs schema 3.3. |
| `roots` | no | where its clones live, as a profile's projects block declares them: working inside one selects the project by rule 4. An entry holding `\|` or a character that is not printable is refused. |
| `settings` | no | sections keyed by source kind (`jira`, `gitlab`, …), each an object, as an organisation's `defaults` are. |
| `tui` | no | the project's own `antler tui` board: `sections`, `refetchMinutes` and (from schema 3.7) `hide`, and nothing else. Needs schema 3.4. See below. |
| `skills` | no | the project's own skill plugins, each `project-<project>`. Central files only, and needs schema 3.5. See below. |

Any other key is refused by name at 3.1, as a profile's is (see
[Schema versions](#schema-versions)); at a higher minor it is ignored with a
warning.

**A project's skills.** A central project config may list `"skills":
["project-<project>"]`. `install.sh` enables each one at local scope in the
project's clones -- its roots, and clones pinned to it with `antler context
--init` -- from an installed pack that ships `plugins/project-<project>/` **and**
declares the project's primary organisation. The project config itself must be
your own (`~/.config/antler/projects/`) or that same pack's. A skill no such pack provides is
named among `antler context --list --json`'s warnings, which `doctor.sh`
reports, and not enabled -- as is every skill of a project whose primary
organisation does not resolve; `antler context --list` shows each project's skills as
`plugin@marketplace` and the same warnings. `install.sh` reads that answer
from `antler context --list --json`'s `projects[].skills` and never works it
out itself, and treats each plugin exactly as an organisation's: enabled at
the main checkout of each clone, kept where it is already enabled, counted
as enabled where a `trace: tracked` clone's committed `.claude/settings.json`
enables it, and removed by `./install.sh --uninstall` -- which removes what
`./install.sh` enabled, and nothing else. `doctor.sh` warns
about a clone that lacks one, and about a clone still enabling a
`project-*` plugin from one of antler's installed packs that no project of
the clone names any more, or from another of its packs beside the one
`antler` names -- printing the `claude plugin uninstall … --scope
local` to run. Such a leftover is said and never removed, by a normal run
or by `--uninstall`: someone may have enabled it by hand, and neither
script can tell. At a schema newer than this `antler`
reads, an entry it cannot read is ignored with a warning. An `org-*` name is
refused: an organisation's skills follow the organisations a project binds.
A repository's own `.antler/project.json` may not list skills: a cloned
repository does not choose what loads in it. Under `trace: tracked`, commit the
plugin to that repository's `.claude/settings.json` instead.

**A project's board: `tui`, from schema 3.4.** A project config can say which
lists `antler tui` opens on for whoever works in that project:

```json
{
  "schema": "3.4",
  "name": "example-project",
  "organisations": { "primary": "example-org", "also": ["antler-public"] },
  "roots": ["~/code/example-project"],
  "settings": {
    "jira":   { "project": "EXP" },
    "github": { "repos": ["example/antler"] }
  },
  "tui": {
    "sections": [
      { "title": "Mainline",       "role": "issues", "issues": { "mine": true } },
      { "title": "Public reports", "role": "issues", "from": "antler-public", "issues": {} }
    ],
    "refetchMinutes": 15,
    "hide": ["Public reports @antler-public"]
  }
}
```

- `sections` is a list of sections written exactly as in your own
  `config.json` (see [The `antler tui` dashboard](#the-antler-tui-dashboard)),
  plus `from`, which names a bound organisation for that section to read
  ([Reading another organisation](#reading-another-organisation-from)).
- `refetchMinutes` is the dashboard's timer, 5 to 1440 minutes, and `0` here
  means **no timer in this project**, overriding one you set globally.
  Absent means the project has no opinion and your own setting applies.
- `hide` is a list of tab titles to leave off the board, as in your own
  `config.json` (see [Hiding a tab](#hiding-a-tab)). It needs schema 3.7:
  below that it is refused (`a project's hidden tabs are read from schema 3.7;
  write "schema": "3.7"`), and an `antler` that reads only up to 3.6 ignores it
  with the higher-minor warning and shows the tab.
- `theme` and `mouse` are **refused by name**: `how a terminal looks is a
  fact about you, not a project; keep it in your own config.json "tui"
  block`. Any other key under `tui` is refused, naming the keys it takes.
- Below 3.4 the whole block is refused: `a project's board is read from
  schema 3.4; write "schema": "3.4"`.

Which layer's board wins, and how your own `config.json` overrides it for one
project, is in [Where the board comes from](#where-the-board-comes-from).

**A newer minor's `tui` is read as far as this `antler` can.** A key directly
under `tui` that this `antler` does not know is ignored with the usual
higher-minor warning: it changes no list. A key **inside a section** that it
does not know is ignored at load too, so every other command keeps working,
but `antler tui` refuses that section by its title when it starts -- `tui
section "<title>" states "<key>", which this antler does not read -- its
project config is a newer schema; update antler, or drop the key` -- because
drawing it without the key would show a broader list under a title claiming
a filter.

**Some keys may not appear anywhere in a project config**, at any depth —
`settings` included — in any case, at any schema minor, central or not:
`sources`, `host`, `hosts`, `credentialKey`, `contract` and `trace`. Each is
refused by its path:

```
"sources" may not appear in a project config: sources, hosts, credential keys and contracts are declared only by an organisation's profile, and trace only by the organisation itself
```

What reaches a server, with which credential, and whether antler may leave
a trace in an organisation's repositories are that organisation's own
profile's to say. A key repeated in one object is refused too, inside `settings` at
every depth: the value a reviewer reads first is not the one the decoder
applies.

### Where one lives

- **Centrally**, as `projects/<name>.json` in an installed pack, or in your
  own `~/.config/antler/projects/` (`$XDG_CONFIG_HOME/antler/projects/` when
  that is set; never beside `$ANTLER_CONFIG`). The file's base name must be
  its `name`: `the file is named "w.json" but declares "name": "widgets"; a
  central project config is named <name>.json`. This is the place for a
  project whose repositories may carry nothing of antler — every
  [`trace: none`](#trace) organisation's — and for one spanning several
  repositories. `$ANTLER_PROFILE_PATH` carries none.
- **In the repository**, as `.antler/project.json` committed to the clone —
  only for an organisation whose own profile declares `trace: tracked`, and
  then everyone who clones it gets the same definition.

The messages that point you at the central directory name the one `antler`
reads: `~/.config/antler/projects/`, or `$XDG_CONFIG_HOME/antler/projects/`
when that is set.

### Which one is used

**Precedence is whole-file, never a merge.** Two definitions of one project
are never combined key by key; one wins and the other is not read for it.

- **Central against central:** every pack's `projects/` is read in pack-name
  order, then **your own `~/.config/antler/projects/` last, so yours wins**
  over any pack's. `antler context` says so: `project "widgets" defined in
  <file> and <file>; <file> wins`, or, when the two bind different
  organisations — the project and its writes have moved to another server —
  `project "widgets": <file> binds it to organisation example-org, <file> to
  organisation acme; <file> wins`.
- **Against a profile's `projects` block:** the project config wins, wherever
  the profile sits on the search path. The deprecated form never wins.
- **A broken file** in your own directory stops every command, as a broken
  profile of yours does. One in a pack skips the whole pack, with the warning
  [Packs](#packs) describes.
- **The repository's file against a central one of the same name:** the
  repository's wins. `antler context` names the file in play on its `config`
  line, and warns about the other: `the central project config for widgets
  (<file>) is not used; <file> in this repository wins`.

On top of whichever file won, **your own `config.json` `projects.<name>`
entry still applies**: its `roots` replace the project's, and its `settings`
override the project's key by key (see
[Where a project key belongs](#where-a-project-key-belongs)).

`antler context` prints the file a run used, and the override when there is
one, only when they apply — a setup with neither reads exactly as it did:

```
  project       widgets
  organisation  acme
  because       .antler/project.json at ~/code/widgets
  config        ~/code/widgets/.antler/project.json
  settings      projects.widgets.settings in ~/.config/antler/config.json
  trace         tracked
```

### How a repository's file is found

**By rule 3's walk**, next to the marker: walking up from the working
directory, the nearer of `.antler.json` and `.antler/project.json` is used,
and in one directory the marker wins — a personal pin beats a shared file.
The reason reads `.antler/project.json at <dir>`.

- **It is the whole definition of its project for the run**, whichever rule
  selects that project: `antler --for widgets …` inside the clone uses it
  too, never a central copy.
- **A linked worktree sees its main checkout's file**, as it sees the main
  checkout's marker — for a bare command and, when nothing is found from the
  worktree itself, for `--for` and `$ANTLER_PROJECT` naming a project too. A
  worktree on a branch that predates the file is still that clone.
- **It never enters the catalog.** `antler context --list`, its `--json`, and
  so `./install.sh` and `./doctor.sh`, are the same from inside a clone as
  outside it. Its `roots` are therefore inert: they are accepted so that one
  file can move between a pack and a repository unchanged, and nothing reads
  them from a repository.

### A repository's file is untrusted input

It arrives with whatever was cloned. Before anything uses it, it has to pass
these checks, in this order, and each refusal starts
`<path> is refused:` and says what to do:

1. **It is the repository's own regular file.** Neither `.antler` nor
   `project.json` may be a symlink — git can commit one, and following it
   would read some other file as the clone's (`it is a symlink; a project
   config in a repository must be the repository's own file`) — and a FIFO or
   a directory is refused (`it is not a regular file`).
2. **It is at most 1 MiB** (`it is larger than 1 MiB`).
3. **It parses**, under every rule above, forbidden keys included.
4. **It names an organisation already installed**, with roles: `it names
   organisation "acme", which is not installed here; a project config in a
   repository may only name an installed organisation`. A cloned file cannot
   bring an organisation of its own. **Every organisation in its `also` is
   checked the same way**, each one installed and resolving: `it names
   organisation "public" in "also", which is not installed here; a project
   config in a repository may only name an installed organisation`.
5. **A project already defined elsewhere keeps its organisation**: `project
   "widgets" belongs to organisation "acme" (<file>), and a project config in
   a repository may not bind it to "other"`. A cloned file may not move a
   known project's writes to another installed organisation's server.
6. **Every organisation it binds is `trace: tracked`** (see [Trace](#trace)):

   ```
   organisation "acme" is trace: none (an undeclared trace reads as none), so its repositories must carry no antler configuration -- remove .antler/ from this repository (git rm -r .antler), and keep the project's config central: projects/widgets.json in a pack, or ~/.config/antler/projects/widgets.json
   ```
7. **It does not move a directory you placed**: `this directory is under
   project "widgets" (organisation acme) by <file>; a repository file may not
   move it to project "other" (organisation acme)`. You place a directory in
   one of two ways:
   - **with `roots`** — a profile's, a project config's, or your own
     `config.json`'s — covering it;
   - **with a marker git does not track** in a directory above the file: one
     untracked or excluded, which is what `antler context --init` writes, or
     one outside any repository. A marker a repository commits is the
     clone's content, not your placement, and is passed over. In a directory
     with no git at all — an exported tarball — a marker above counts as
     yours. When git cannot answer whether a marker is tracked, that marker
     can refuse the file but never vouch for it.

   The same project under the same organisation is not a move, and neither
   is a project of the organisation an organisation-only pin names.

   A `.antler.json` the repository commits is judged the same way when rule
   3 picks it: selecting another project or organisation than your `roots`
   or your own pin above the clone placed it in is refused with the same
   message, naming the marker. Your own untracked marker is how you override
   a placement on purpose, and is not judged. A marker of either kind is
   read only as a regular file of at most 64 KiB: a symbolic link, a FIFO
   or a device in its place is refused by name, and `antler context --clear`
   removes it.

**Refused means refused, not replaced.** A file that fails is an error
wherever it would have been used — rule 3 reaching it, or `--for` or
`$ANTLER_PROJECT` naming its project — and is never quietly swapped for a
central copy of the same project. Where another selection wins instead — a
different `--for`, or a nearer or same-directory `.antler.json` — the file is
not used and a warning says why: `<path> is not used (--for flag selected
acme): <reason>`, or `<path> is not used: <marker> selects <name>`. That
is the way to keep working in a clone until the file is removed upstream.
A file whose name is also an installed organisation's stands in front of
that organisation for a bare `--for <name>` inside the clone, so its refusal
ends `"<name>" is also an organisation; say org:<name> to select it`.

### Profiles' `projects` blocks are deprecated

A profile's `projects` block still loads under every 3.x schema, and will be
dropped by a later major. `antler context --list` names each profile still
carrying one, and `--list --json` carries the lines as `deprecations`:

```
  deprecated: profile acme declares projects widgets in its projects block, which is deprecated; move each to projects/<name>.json -- in a pack, or ~/.config/antler/projects/
```

The line is said there and nowhere else: not by `antler context`, not among
any run's warnings, and not by `./doctor.sh`. To migrate one project, write
its entry out as a project config — `"organisation": "acme"` becomes
`"organisations": {"primary": "acme"}`, and `roots` and `settings` stay as
they are — into the pack the profile ships in, or into
`~/.config/antler/projects/<name>.json`, then remove it from the profile.
Until you remove it the project config already wins, with a clash line in
`antler context`.

## A project binding several organisations

**A project can read from more than one organisation, and still writes to
one.** The worked case is an in-house project whose bug reports live on a
public GitHub: one clone, two trackers, and they must never be confused. The
project config names the organisation that owns the work as `primary`, and
the others under `also`:

```json
{
  "schema": "3.3",
  "name": "example-project",
  "organisations": { "primary": "example-org", "also": ["antler-public"] },
  "roots": ["~/code/example-project"],
  "settings": {
    "jira":   { "project": "EXP" },
    "github": { "repos": ["example/antler"] }
  }
}
```

**It needs schema 3.3**, because a non-empty `also` is a new allowed value
(see [Schema versions](#schema-versions)). Below 3.3 it is refused:
`organisations.also: binding more than one organisation needs schema 3.3;
write "schema": "3.3"`. An entry is refused too when it holds a character
that is not printable, names the primary, appears twice, or is qualified --
`"also"` names organisations and nothing else, so `org:antler-public` is
refused with `write "antler-public"`.

### Primary, and the organisation that acts

- **The primary answers anything unqualified and takes every write.**
  `antler issues`, `antler mine` and `antler pr list` read the primary
  exactly as they would with no `also`, so binding a second organisation
  changes nothing silently.
- **The others are read-only unless named.** A ref naming one of their
  sources (`antler-public-github:#42`), or `--for antler-public`, reaches
  one; `--all-orgs` reads every one. A bare key that only another
  organisation's tracker could claim is refused, never routed there -- see
  [A key names one organisation](antler.md#a-key-names-one-organisation) for the rules.
- **`--for <organisation>` narrows rather than leaving the project** when the
  project binds that organisation: the same project, settings and marker,
  with that organisation acting. `antler context` then says `because --for
  flag, within project "example-project" (<the rule that selected it>)`.
  `$ANTLER_PROJECT` and a `.antler.json` never narrow, and `--for` naming an
  organisation the project does not bind leaves the project, as it always
  has.

`antler context` names every bound organisation on a `bound` line, primary
first, and after the acting organisation's roles lists each other one's
under `<organisation> -- read only unless a ref or --for names it`. Each line
appears only when a project binds more than one, so every other setup reads
as it did.

**In `antler tui` the same rule holds, per section.** A section with no
`from` reads the organisation acting this run; a section naming `from` reads
that bound organisation, and its tab says `@<organisation>`. A row it shows
is that organisation's: opening it, or a write on it, goes to that
organisation's host, and a write there that does not reach the primary
prints the `target:` line before it asks.
See [Reading another organisation: `from`](#reading-another-organisation-from).

### Which organisation a project setting reaches

**A project's settings follow the kind they name.** A `settings` section
`<kind>` -- in the project config, in your `config.json`'s
`projects.<name>.settings`, or in a clone's marker -- applies to a bound
organisation when it is the primary, or when **none of the primary's roles is
filled by a source of that kind**. In the example above, `example-org` fills
its roles from a Jira and no GitHub, so:

- `github.repos` reaches `antler-public`, the only organisation with a GitHub;
- `jira.project` stays `example-org`'s, and never becomes `antler-public`'s
  project key.

A non-primary organisation sharing a kind with the primary reads that section
from its own organisation's `defaults` and your bare `config.json` sections,
as it would outside the project. `antler config --for antler-public` prints
exactly that view.

### An `also` organisation that does not resolve

One organisation's breakage never stops the rest. In a central project
config, an `also` organisation that is not installed, or whose chain does not
resolve, is a clash line at every load:

```
project "example-project" binds organisation "antler-public", which no profile declares; its sources are not read for this project
```

The project still resolves for its primary, and nothing reads the broken
organisation's sources: a ref naming one is refused with that reason
(`source "<s>" is organisation "antler-public"'s, which this project binds
but does not read: ...`), `--for antler-public` fails as it would anywhere, and
under `--all-orgs` its block is a failed one, with that reason and a
non-zero exit. `antler context` marks it `(does not resolve)` on the `bound`
line and gives the reason under its heading.

**A repository's own `.antler/project.json` is stricter**, because it arrives
with the clone: every organisation in its `also` must be installed and
resolve, and be `trace: tracked`, or the file is refused (checks 4 and 6 in
[A repository's file is untrusted input](#a-repositorys-file-is-untrusted-input)).
It may bind an `also` organisation a central copy does not -- precedence is
whole-file -- but it only ever references organisations you installed, it
cannot change the primary of a project defined elsewhere, and what it adds
reads only when named.

**Your `config.json` cannot add one.** Its `projects.<name>` entry narrows
where a project lives and how it is configured, never whose servers it
reads: `organisations` there is ignored with a warning, like any key other
than `roots` and `settings`. A profile's deprecated `projects` block cannot
bind one either.

### Trace and skills across the bound set

- **Trace is the strictest of the bound organisations**, lineage included:
  one `none` among the primary, the `also` organisations and their ancestors
  makes the whole project `none` (see [Trace](#trace)). `antler context
  --list --json`'s `projects[].trace` is that answer.
- **Every bound organisation's plugins are enabled in the project's clones**,
  except another pack's organisation bound by a pack's project.
  `./install.sh` enables `org-<organisation>` for the primary and each
  enabled `also` organisation in turn, each followed by its ancestors nearest
  first, at local scope as always. An `also` organisation that is not
  declared, or does not resolve, enables nothing and is said by name
  (`skipped org-<o> in <root>  (...)`); `./doctor.sh` warns about it. Both
  read which `also` organisations to enable from `antler context --list
  --json`'s `projects[].alsoEnabled` -- all of `also` for your own project
  config, and for a pack's project only what that pack declares ([A pack's
  project belongs to its own
  organisation](#a-packs-project-belongs-to-its-own-organisation)).

## Trace

**An organisation's `trace` says whether work done for it may leave a trace
of antler in its repositories.** It is declared on the organisation,
in its own profile, at schema 3.1:

```json
"organisations": {
  "acme": { "roles": { "issues": "acme-jira" }, "trace": "tracked" }
}
```

| `trace` | The marker | A project config in the repository | The organisation's plugin |
|---|---|---|---|
| `none` (the default) | untracked, and excluded through git's own exclude file | refused if found | local scope only |
| `tracked` | may be committed | allowed, and preferred | local scope, or the repository's own `.claude/settings.json` |

- **An undeclared trace reads as `none`.** So does every path that cannot be
  sure: an organisation that is not installed, and a profile whose integer
  `"schema"` predates the key (its `trace` is ignored with the usual
  warning).
- **Only an organisation's own profile declares it.** On a roleless overlay —
  which is what `antler fields import` writes — it is refused (`trace is
  declared where its roles are; an overlay may not set it`), so a fields
  fragment cannot opt an organisation in. A value other than the two is
  refused. A project config may not carry it at all, and a marker carrying
  it is warned about and ignored: `<path> sets "trace", which is ignored:
  only an organisation's own profile declares it`.
- **The strictest bound organisation wins.** A project is `tracked` only when
  every organisation it binds is -- its `primary` and each one in
  [`also`](#a-project-binding-several-organisations), and every ancestor of
  each, as [along a chain](#trace-along-a-chain). One `none` among them makes
  the whole project `none`.

`antler context` prints a `trace         tracked` line only when the run is
tracked, as a profile spells `none` by saying nothing. `antler context
--list` ends a tracked organisation's row with `trace tracked`, and
`--list --json` always carries `trace`, on organisations, projects and
pinned clones.

**`antler context --init --tracked` writes a marker meant to be committed.**
It is mode 0644, and no exclude line is written. A marker already there for
the same selection is left as it is, mode included, unless `--force` is
given; with `--force` a plain `--init` sets it back to 0600. It is refused without
`--init` (`--tracked only goes with --init`), and refused by name under
`none`:

```
--tracked writes a marker meant to be committed, and acme is trace: none -- its repositories carry no trace of antler; run antler context --init without --tracked
```

If an exclude line already hides `.antler.json`, it says so and names the
exclude file, and leaves the line alone: removing a line you wrote is not its
call. Under `tracked`, a committed marker draws no `is tracked by git`
warning. That warning is judged by the stricter of the run's trace and the
trace of the project whose `roots` place the directory, so a committed marker
selecting a tracked organisation inside a clone you placed under a `none`
project is still warned about.

**`./doctor.sh` fails on antler configuration committed to a `none` clone.**
Its Trace section looks at every clone it knows — each project's `roots` and
each pinned clone, at its main checkout — and at the strictest trace any
of them is named under. In a `none` clone it fails on a committed
`.antler/` or `.antler.json`, and on a committed
`.claude/settings.json` or `.claude/settings.local.json` enabling one of
antler's `org-*` or `project-*` plugins: that entry names the organisation in
a repository that must carry no trace of antler.

**Under `tracked`, the repository's own `.claude/settings.json` may enable
the organisation's plugin for everyone.** A plugin enabled in the clone's
committed `.claude/settings.json` counts as enabled: `./install.sh` skips
local enablement for it, and `./doctor.sh` reports it as `(committed in
.claude/settings.json)`. `./install.sh` never writes a tracked file itself.

## Where a project key belongs

This is the one modelling decision that is easy to get wrong, and getting it
wrong is silent.

- **An organisation that is effectively one project** may carry
  `defaults.jira.project`. Every unqualified listing then answers about it,
  which is correct because there is nothing else it could mean.
- **An organisation compounding several projects must not.** Put the key on
  the project instead, in a [project config](#project-configs) —
  `~/.config/antler/projects/widgets.json`, or `projects/widgets.json` in
  the organisation's pack:

```json
{
  "schema": "3.1",
  "name": "widgets",
  "organisations": { "primary": "acme" },
  "roots": ["~/code/widgets"],
  "settings": { "jira": { "project": "WIDG" } }
}
```

A profile's `projects` block of the same shape still works, and is
[deprecated](#profiles-projects-blocks-are-deprecated).

A profile `antler setup` writes carries its project the first way, as
`defaults.jira.project` (and its repositories under `defaults.<kind>.repos`):
it is the person's own workspace, the "effectively one project" case above.
It writes no project config and never `defaultProject`, which is resolution
rule 5 and outranks `defaultOrganisation` (rule 6), so a `defaultProject`
overrides every later `antler setup default`. If one is already set, setup
says so and names `antler config unset defaultProject`.

A project's settings beat both the organisation's defaults and a bare section
in your config. With `roots` set, working inside that directory selects it by
rule 4, so the right key applies without your naming it.

A project's `roots` also decide where its organisation's skills load. When the
checkout carries `plugins/org-<organisation>/`, `install.sh` enables that
plugin at Claude Code's local scope for each root that exists and is inside a
git repository -- through the `claude` CLI, never by writing a settings file --
and never at user scope, so those skills are offered in that organisation's
clones and nowhere else. Local scope is kept at the repository's main
checkout, so a root that is a subdirectory or a linked worktree is enabled
there, and every worktree of that clone inherits it. `doctor.sh` warns about a
root that lacks it, and fails if the plugin is enabled at user scope, one of
its skills sits in `~/.claude/skills`, or the cached `antler` plugin
still carries one.

**A project's `roots` are its author's paths, so yours go in your config.**
Somebody who cloned into a different directory than the profile or project
config names would otherwise never be matched by rule 4, and `install.sh`
would never find the clone to enable the organisation's skills in.
`config.json` takes a `projects` block that sets, for a project defined
elsewhere, where it lives on this machine and which of its settings you
override:

```json
"projects": {
  "widgets": {
    "roots": ["~/src/widgets", "~/src/widgets-mock"],
    "settings": { "jira": { "project": "WIDGTEST" } }
  }
}
```

A declared `roots` list replaces the project's roots; it is never merged with
them. `"roots": []` says this machine has no clone of that project, and an
entry with no `roots` key leaves the project's alone.

**`settings` overrides the project's own settings key by key**, whichever
file defined the project — a profile's block, a central project config, or a
clone's `.antler/project.json`. It sits above the project's settings and
below a clone's marker, so the narrowest scope still wins (see
[Where configuration comes from](#where-configuration-comes-from)). An override merged
key by key is otherwise invisible in what a run resolved to, so `antler
context` names it on a `settings` line: `settings      projects.widgets.settings in
~/.config/antler/config.json`. `antler config set
projects.widgets.settings.jira.project WIDGTEST` writes one. A `tui` section
inside it is not applied, and `antler context --list` warns about it as
`projects.widgets.settings.tui in <your config.json> is ignored, because a project's board is
written as projects.widgets.tui, beside settings rather than inside it`.
`settings` that are not sections of objects
are set aside whole, with a warning naming the entry --
`projects.widgets.settings is ignored, because projects.widgets.settings is
not an object; settings are sections keyed by source kind, such as "jira"` --
so `antler config unset projects.widgets.settings` still runs to fix it.
`antler config set` refuses to write either.

**`tui` is that project's board for you**, above the project's own and
below nothing: see [Where the board comes from](#where-the-board-comes-from).

`roots`, `settings` and `tui` are the only keys an entry reads: `organisation` there
is ignored, because which organisation a project belongs to is shared
knowledge, in a profile or project config, where everyone reads the same
answer. `antler context --list` warns about an ignored key under the entry's
name (`projects.<name>`), and about a name nothing declares, and it names
your config file as where the roots came from. A warning rather than an
error, so a mistake there never stops the command you would run to find it.
`install.sh` and `doctor.sh` read roots through `antler context --list
--json`, so they follow the override with nothing else to change.

**A key no scoped layer declares still falls through to your config's bare
section, and across organisations that is how a wrong answer happens.** A
global `jira.project` written for one organisation is applied to every other
one that does not override it -- a listing then asks the wrong server about a
project it has never heard of, and gets an empty result rather than an error.
Keep organisation-specific values out of the bare sections: put them on the
organisation's own profile, or on a `projects` entry.

Giving a many-project organisation an organisation-level default would make
every unqualified `antler issues` quietly answer about whichever project got
written down — wrong without saying so, which is worse than being asked.
With no project resolvable, `antler issues`, `antler issue fields` and
`antler issue create` refuse by name and tell you to pass `--project <KEY>`.

**Ticket keys from branch names have their own list.** `antler pr <id> --issue`
reads a key such as `ACME-12` out of a branch name or a title, and keeps only
keys whose project is one this organisation uses, so `UTF-8` and `CVE-2024`
are not taken for tickets. It counts every registered `jira.project`, plus
`jira.issueKeyPrefixes`:

```json
"defaults": {
  "jira": { "project": "ACME", "issueKeyPrefixes": ["ACME", "ACMEUX"] }
}
```

The list is for projects whose tickets name branches but which no listing
should default to. Unlike `project`, it changes nothing `antler issues` lists.
With neither set, every key-shaped token counts.

**`antler config --init` writes no project key.** The starter it creates is exactly
`{"defaultOrganisation": "<resolved organisation>"}` — never the resolved
project key or repo list, which is exactly the bare-section mistake above.
Put those on the organisation's profile or a `projects` entry instead, per
the rules on this page.

## Checking it worked

```sh
antler context          # which organisation and project resolved, and WHY
antler context --list   # every source, organisation and project, and the file it came from
antler config           # the effective settings, after all layers are merged
antler auth list        # which credentials the RESOLVED organisation uses
antler auth test        # checks them; --all covers every profile's credentials
antler whoami           # end to end: every credential against its server
./doctor.sh          # full health check; --offline skips the host probes, --dev adds antler's own developer checks
```

`antler context`'s `because` line is the one to read when resolution surprises
you — it names which of the seven rules fired. When a project config is in
play its `config` line names the file, and a `settings` line names your own
override of it (see [Project configs](#project-configs)).

`antler context --list` is the fastest way to confirm a profile was discovered at
all: if your file is not listed, it is in the wrong directory or its JSON does
not parse, and neither failure is otherwise loud. Its last block,
`searched for profiles in`, names every directory it read, so a file in the
wrong one is a comparison of two paths.

`antler auth list` and `antler auth test` act on the credentials the **resolved**
organisation's roles use, not every credential every discovered profile
declares, so a second organisation's missing token does not fail `antler
auth test` under a `--for` that never touches it. `--all` lists or tests the whole
inventory instead, and `list --json`'s rows carry `inScope` so a script can
tell the two apart.

## Overriding a single setting

For a one-off, prefer a flag: `--project`, `--repo`, `--for`. For something
durable, put it in your config file under the source's **kind**:

```json
{
  "defaultOrganisation": "acme",
  "jira":   { "project": "OTHER" },
  "github": { "repos": ["acme/widgets", "acme/gadgets"] }
}
```

Settings are keyed by kind, not by role — which is what lets one lookup answer
for all three roles of a GitLab or GitHub source.

`antler config set`, `get` and `unset` edit that file one key at a time,
instead of by hand. A change `antler` would not load is refused and the file
is left as it was:

```sh
antler config set jira.project OTHER      # write one key
antler config get jira                    # one key, as your file has it
antler config unset jira.project          # remove it again
```

`get` reads your file, not the merged result; `antler config` prints the
effective settings. See `docs/antler.md` for quoting a value that looks like
JSON.

## The approval log switch

`approvalLog` is a boolean at the top of your own config file, and the only
switch for the approval log (`hooks/antler-approval-log`, which the plugin
registers). It is off unless it is `true`:

```sh
antler config set approvalLog true    # record each Bash prompt you approve
antler config unset approvalLog       # stop recording
```

Switched on, every Bash command line you approve at a prompt, in every
project, is appended, with credential-looking values masked, to
`~/.local/state/antler/approvals.jsonl`; [docs/antler.md](antler.md#the-approval-log)
says what each entry holds and how the file is rotated.

It is yours alone, like `defaultOrganisation`: no profile, pack, project config
or marker can set it, and the hook does not layer anything. It reads the one
file `antler config set` writes -- `$ANTLER_CONFIG` when that is set, else
`antler/config.json` under `$XDG_CONFIG_HOME` or `~/.config` -- and only the
JSON value `true` turns it on; `config set` refuses any other value for it.

## The `antler tui` dashboard

`antler tui` lands on the **Overview** and a dashboard of **sections** — one list
each, with its own tab. The Overview is not something you write: it is always
the first tab, and the sections that follow it are the tabs the board derives and
then the ones you declare. Your own live in your own config file, under `tui`, beside
`defaultOrganisation` and for the same reason: which lists you want on your
landing screen is a fact about you, not about the organisation you are working
for, so no shipped profile carries any. A project can carry a board of its
own, and your config file can override one project's; which one `antler tui`
draws depends on where it starts (see
[Where the board comes from](#where-the-board-comes-from), below).

What the tab bar looks like, what its counts mean and which keys move between
tabs is in [docs/antler-tui.md](antler-tui.md#the-dashboard). This section is about
what you write down. You need write nothing: `antler tui` opens on the Overview, [derives
tabs](#tabs-the-board-derives) from the project it starts in, and what you write
adds to them, or leaves some of them off with [`hide`](#hiding-a-tab). `"role":
"overview"` is not a role you can write: a section naming it is refused as an
unknown role.

```json
{
  "defaultOrganisation": "acme",
  "tui": {
    "sections": [
      { "title": "Open PRs",       "role": "code",   "code":   { "state": "open" } },
      { "title": "Assigned to me", "role": "issues", "issues": { "project": "ABC", "mine": true } }
    ]
  }
}
```

That block is meant to be copied, so every field in it is one no source has to
declare a capability for, and its issues section names a project. It starts
`antler tui` on an Atlassian Data Center organisation (Jira, Bitbucket and
Confluence) and on an all-GitLab organisation with one repository or several,
alike. It has no wiki section because every wiki field needs a declaration: a
wiki section is always a search, and only Confluence's wiki can be searched.
On an organisation that fills no code or no issues role, the section for that
role is refused by its title (`tui section "Open PRs" needs the code role,
which this organisation does not fill`); where the role's source cannot be
opened -- code on Bitbucket Cloud, which no adapter serves -- the section is
left off the board instead, with the reason under `?`. Change `ABC` to a
project of your own — a project key on Jira, a repository path such as
`group/project` on GitLab.

The seven fields it states none of — a code section's `mine`, `sprint`, `jql`,
`space`, `cql`, `reviewer` and `reviewerMine` — are the ones a source has to declare, and
a section naming one against a source that does not stops `antler tui` from
starting. They are documented below,
with which sources have them today. Adding one to the block above is how you
would turn a copyable example into one that breaks the tool for whoever pasted
it, which is why it states none:

```json
{ "title": "Mine",        "role": "code",   "code":   { "mine": true, "state": "open" } },
{ "title": "Sprint bugs", "role": "issues", "limit": 30,
  "issues": { "project": "ABC", "sprint": true, "jql": "type = Bug AND statusCategory != Done" } },
{ "title": "Runbooks",    "role": "wiki",   "wiki": { "space": "OPS", "cql": "label = runbook" } }
```

The first needs a code host that can narrow a listing to its author, which
Bitbucket, GitLab and GitHub all declare. The second needs a tracker
with sprints, which only Jira has, and it and the third are sharpened with a
raw query — worth having on a Jira tracker and a Confluence wiki, which declare
all of it. On a GitLab organisation the second and third are not declared, and each is
refused by name when `antler tui` starts — the first of them in your list, since
the refusal stops the program at the first offending section rather than
skipping it, so having more than one costs a run each to find.

**What a section sends.** Each one asks the question the equivalent `antler`
command asks, built by that command's own code, so a tab and the command
cannot disagree:

| section | the same as |
|---|---|
| `code` | `antler pr list --state <state>` with its `mine` / reviewer filter, once per repository it covers — the ones it names, else every configured one. An unstated `state` is that flag's own default, `open`. |
| `issues` with `mine` | `antler mine [--project <project>]`: assigned to you and not Done. |
| `issues` otherwise | `antler issues --project <project> [--sprint] [--assignee <login>]`, newest first; the project falls back to the configured one, as that command's does. |
| `issues` with only `jql` | `antler issue query "<jql>"`, sent as written. Beside other fields, it narrows their query: `(<jql>) AND …` — so there it may not carry its own `ORDER BY`, which is refused at load. |
| `wiki` | a `space` is what Enter on the spaces list asks for; a `cql` goes through `antler cql`'s own rule for bare words; both together narrow the space by the query, as `space = … AND (<cql>)`, so a `cql` beside a `space` may not carry its own `ORDER BY` either. A wiki section stating neither has nothing to search and is refused by title when `antler tui` starts, on every host. |
| `notifications` | `antler log -n <limit>`: what changed since you last looked, then what waits on others, then what waits on you. See below. |

An issues section reaches your tracker in the form it reads — JQL for Jira,
GitLab's and GitHub's own filters for theirs — which is what `antler issues` and
`antler mine` already do.

**Known gap once a tab is fetched.** This one fails that section's own tab
rather than refusing when `antler tui` starts:

- an unrecognised `code.state` is refused by every code host, but when the tab
  is fetched rather than when `antler tui` starts.

Every section has a `title` (unique among the ones you write — it is what a tab and a refusal say; a derived tab may share one), a
`role` (`issues`, `code` or `wiki` — the same three words your organisation's
roles use — or `notifications`), and an optional `limit` (how many rows to
fetch; 0 or omitted means the screen's own default — a negative number is
refused). Beyond that it may state fields from **its own role's block only**:

| role | fields |
|---|---|
| `issues` | `project`, `mine`, `assignee`, `sprint`, `jql` |
| `code` | `repos`, `state`, `mine`, `reviewer`, `reviewerMine` |
| `wiki` | `space`, `cql` |
| `notifications` | none |

### A notifications section

```json
{ "title": "Inbox", "role": "notifications" }
```

is `antler log` on a tab: the same entities (your open issues, the open pull
requests you wrote or review in every configured repository, and what you
watch), judged on the same clock and badged the same way — `NEW` and `UPD` for
a change since you last looked, `WAIT` for a pull request quiet on somebody
else, `YOU` for one quiet on you, past the same `notif.staleHours`. Its `limit`
is `antler log -n`, per source, and defaults to that command's 30. It has no
fields because every filter it has is the one `antler log` applies; `notifications`
is a word a section's `role` can say and not a role an organisation fills, so no
profile names it.

**It never marks anything seen**, and neither does anything else in `antler tui`:
this tab's whole content is the marks, so a tab that marked what it showed
would empty `antler log` the first time you looked at it. It does not prune a ping
either, which a plain `antler log` run does. Opening a row opens the same pull
request or issue screen any other list does, which marks nothing; a row leaves
the tab when `antler log --seen`, or `antler pr` / `antler issue` in a terminal, marks
it. With no marks at all yet, every row is `NEW` and the first row says so.

**It is refused, by title, where it cannot be told right**, and it is stricter
than `antler log` in one place. It needs an issues role, since `antler log` finds
your issues there -- in JQL on Jira, and with the tracker's own assignee filter on
GitLab and GitHub. And it needs a code host whose **activity feed** `antler` reads,
which today is Bitbucket Data Center and GitLab -- GitLab keeps no feed of its
own, so `antler` assembles one from a merge request's notes and approvals:
without one `antler log` falls back to each pull request's own
updated stamp, and Bitbucket's is measured not to move for a comment or a
verdict, so on a host nobody has measured a tab could quietly miss exactly the
change it exists to show. On a GitHub code host the section is
therefore refused when `antler tui` starts; it comes back on its own when that
host's adapter reads a feed.

**Rows from another organisation the project binds are shown.** A watch can
name another bound organisation's source, and `antler log` reads it from that
organisation. When the acting organisation can answer a notifications section
at all, `antler tui` opens every other organisation the project binds when it
starts, so such a row is shown with its ref as its label, and opening or
writing on it goes to that organisation, as on a `from` section's row (see
[Reading another organisation](#reading-another-organisation-from)). Opening an
organisation reads its credential, which `antler log` already does for such a
watch. One that cannot be opened does not stop `antler tui`: its rows are left
out and counted in the section's notes, under the rows, followed by one line
for each such organisation:

```
1 watched item(s) on other organisations — open with antler show <ref>: antler-public-github:#42
antler tui cannot open organisation antler-public's rows: <why>
```

A notifications section takes no `from`: it already reads every bound
organisation's watched items.

**What it costs.** One load of the tab asks: who you are (1), your issues (1),
the open pull requests of each configured repository (one each), each watched
entity outside that scope (one each), and the activity feed of every pull
request in scope whose own stamp is not newer than your mark (one each) — the
same requests one `antler log` run makes. That is why the board has no
notifications tab of its own (the Overview's `Needs you` widget reads the same
scan once per load): on a host with a budget of a few requests a second, a
dashboard with one pays that whenever its tab is first shown and at every `r`
on it. Add it to your own list when you want it.

`mine` means authored by, or assigned to, whoever your credential is. On a
`code` section it is the code host's own question: Bitbucket and GitLab
answer it from their listing, GitHub through a repository-scoped search
(`author:<login>`).
`reviewerMine` means pull requests **you** are a reviewer on; `reviewer` names
somebody else. They are two keys rather than one because "me" is a filter each
server expresses in its own terms, not a login `antler` looks up first — a section
may state one or the other, not both. An issues section's `mine` and
`assignee` are the same pair and follow the same rule: no `antler` command asks
for both, so a section stating both is refused by title.

**Bitbucket, GitLab and GitHub support both.** Each filter was measured
against a real server before it was trusted: a reviewer filter a server
quietly ignored would answer "waiting on my review" with every open pull
request, which is what GitHub's plain pull-request listing does -- so on
GitHub both go through a repository-scoped search instead
(`review-requested:<login>`, where `reviewerMine` means a review still
requested). A source that declares neither refuses a section naming one when
`antler tui` starts, by that section's title (the first rule below), which is
why neither block above states one.

Six rules are worth knowing before you write one:

- **A field is only accepted where the source declares it.** `jql` needs a
  tracker that speaks JQL — Jira does; GitLab and GitHub have query languages
  of their own, which a section's `jql` is not written in — `sprint` needs one with sprints, which is Jira and neither GitLab (whose
  nearest thing is an iteration) nor GitHub (a milestone), `space` and `cql`
  need a wiki that declares a query, which is Confluence and not GitLab —
  a wiki section is always a search, even one naming a space alone — and
  `reviewer` and `reviewerMine` need a source that can filter a pull-request
  listing by reviewer, and a code section's `mine` needs one that can filter it
  by author, which Bitbucket, GitLab and GitHub all do (GitHub through a
  repository-scoped search, where `reviewerMine` means a review still requested).
  A section of yours naming one
  against a source without it is refused **when `antler tui` starts**, by that
  section's title, rather than showing you an empty tab you would have to guess
  about. A **derived** tab that cannot be answered is dropped instead of
  refusing, because a tab you did not write must not stop the tool from
  starting; the tab row names it and `?` says why. Other values, `state` among
  them, are the server's own vocabulary and are not checked when `antler tui`
  starts — see the known gaps above for what a wrong one does once a tab is
  fetched.
- **An issues section with no `project` covers every configured project.**
  A GitLab or GitHub tracker searches one repository at a time, so a section
  naming none asks each configured repository and merges them, newest first;
  with no repository configured at all it is refused by title when `antler tui`
  starts. Jira searches
  across projects, and a section naming none there covers every key the
  organisation registers, as `antler issues` does.
- **The board is the Overview, then the derived tabs, then yours.** Your
  `tui.sections` replace nothing: they follow the [derived
  tabs](#tabs-the-board-derives), which follow the Overview.
  `"sections": []` is the Overview and the derived tabs alone. Only when every
  tab is [hidden](#hiding-a-tab), the Overview included, does `antler tui` open
  on its system menu.
- **Sections are never merged across layers.** A profile and an
  `.antler.json` marker supply none. A project config's `tui` and your own
  `projects.<name>.tui` each supply a whole list, and the first layer stating
  one wins (see [Where the board comes from](#where-the-board-comes-from)).
- **`tui.refetchMinutes` refetches every tab you have looked at on a timer, and
  is off unless you set it.** Absent or `0` means no timer: a refetch spends the host's
  request budget with nobody watching, so it is something you turn on. A value
  from 5 to 1440 (a day) is the interval in whole minutes, written beside
  `sections` — `"tui": {"refetchMinutes": 30, "sections": [...]}` — and it
  covers the Overview too. A tab you have not opened yet is not
  refetched, because it was never fetched (see
  [docs/antler-tui.md](antler-tui.md#the-dashboard)); a running build on the CI
  tab follows the timer as well. A value outside that range is refused
  by name when `antler tui` starts, rather than rounded to the nearest one it
  would take; every other command still runs.
- **`tui.mouse` is off unless you set it to `true`.** Off, a plain drag
  selects text as it does anywhere else and the wheel is your terminal's.
  On -- `"tui": {"mouse": true}`, or `antler tui --mouse` for one run -- the
  mouse wheel scrolls the pane under the pointer and a plain drag no longer
  selects text (a modifier-drag still does). See `docs/antler-tui.md`.
- **A key `antler` does not know is refused, not ignored.** A misspelling such as
  `reviwer`, or a role's key written at the section's top level instead of
  inside its `issues`, `code` or `wiki` block, would otherwise load as a
  section with no filter at all. The refusal names the section by its title,
  and like any other malformed value in your config file it stops every `antler`
  command until it is fixed.
- **A section naming a role your organisation does not fill is refused the
  same way, by its own title.** A `wiki` section with no Confluence or GitLab
  wiki configured, for instance, is refused before `antler tui` starts rather than
  offered as a tab that fails the moment you open it.

### Tabs the board derives

With nothing written down, `antler tui` still builds tabs from what the
project it starts in already knows. Deriving reads configuration only, so it
costs no request, and each tab is dropped, not refused, when the organisation
cannot answer it:

| tab | titled | when |
|---|---|---|
| the project's issue list | the Jira project key, or on GitHub and GitLab the repository | the organisation fills the issues role **and** names a project there -- on GitHub and GitLab, where an issue lives in a repository, that is the one remembered repository (or a `github.project` naming `owner/repo`; an owner alone is not one). With none, or several repositories, it derives nothing and says so under `?`: without a project the tab would list every issue the server holds under a title claiming one. |
| one tab of open pull requests per remembered repository | the repository's slug; the full name when two remembered repositories share a slug | the organisation fills the code role and a repository is remembered. It is a code section stating `state: open` over that one repository. |
| `CI` | `CI` | the organisation fills the `ci` role and a repository is mapped to a job. Recent builds, newest first, across the mapped repositories, read-only; see [docs/antler-tui.md](antler-tui.md#the-dashboard). A CI source that cannot be opened, or cannot list a project's builds in one request, costs the tab and puts a line under `?`; it never stops `antler tui`. |

A role the organisation does not fill derives no tab and says nothing: that is
a configuration without it, not a fault.

**On Jira Data Center the issue list's slot may hold boards instead.** When the
organisation's issues role is a Jira Data Center and names a project, up to three
of that project's boards take the project issue list's place, each titled by the
board's name: the boards holding an open issue of yours, the most recently
updated first. Unlike the tabs above, this costs requests: one for the project's
boards and one per board checked (at most ten), read before the terminal opens
under one five-second deadline shared by every organisation the project binds.
A server that does not answer in time, refuses, or holds no board of yours
keeps the plain issue list and says why under `?`. Nothing here is configured:
there is no key to ask for a board or to set how many, and the three are not
chosen by `tui.sections` (a `jira-board` role is refused there). The boards
the tabs leave out are the **Boards** row of the `1` Issues menu; see
[docs/antler-tui.md](antler-tui.md#jira-boards).

A card's story points are the custom field Jira names `Story Points`,
resolved by name like every custom field. If your server names it otherwise,
pin it in `jira.fields` (`"fields": {"story_points": "customfield_10016"}`, an
id: see [docs/antler.md](antler.md)); with no field that resolves, the cards
simply show no points.

**Where they go.** Order is by who asked for the tab:

- The **Overview** is always first, and is the landing screen.
- The derived tabs come next, and your sections after them.
  `"sections": []` is therefore the Overview and the derived tabs.
- **A section of yours never replaces a derived tab, whatever its title.** A
  section titled `PROJ` beside a derived `PROJ` is a second tab, with its own
  rows; each tab's cached rows are keyed by what it reads as well as by its
  title.

**Other organisations a project binds.** Each other bound organisation's
derived tabs follow the acting one's, in the order the project binds them, and
each is labelled `@<organisation>`, as a `from` section's is. They are opened
only after your declared sections have been accepted, so a refusal of those
still comes before any other organisation's credential is read. One that
cannot be opened costs its derived tabs and a line under `?`
(`antler tui cannot open organisation <name>'s tabs: <why>`), never the
program.

### Hiding a tab

`tui.hide` is a list of tab titles to leave off the board, written beside
`sections` in your own config, in a project config (schema 3.7) or in your
`projects.<name>.tui`:

```json
{ "tui": { "hide": ["Overview", "CI"] } }
```

An entry is a tab's label as the tab bar draws it, without the count: `Title`
for the acting organisation's tab and `Title @<organisation>` for another's.
One entry hides **every** tab with that label, a derived one and a section of
yours sharing a title alike. `"Overview"` hides the Overview, and the first tab
that remains lands instead. An
entry naming no tab is not an error, because derived titles come from the
configuration and change under you; it becomes a line under `?`: `tui.hide
names "<title>", which is no tab on this board.` An entry naming a tab that
was dropped -- one `antler` could not show, such as a CI tab whose source
cannot be opened -- is not such a line: that tab exists to name, and hiding it
also takes its "not shown" off the tab row and its note out of `?`. Hiding
every tab, the Overview too, leaves the landing menu, as an empty board does.

A board tab is hidden by the board's name: `"hide": ["Team board"]`. A board's
name is read from the server before the hide is applied, so naming one that the
server did not rank into the three tabs, or naming one while the slot failed
(Jira unreachable, the deadline passed), is an entry naming no tab, and says so
under `?` as any such entry does. When the slot failed that is a second line
beside the slot's own note, one for the failed read and one for the hide that
found nothing to hide; the plain issue list the slot fell back to is hidden by
the project key.

Hiding is applied to the finished board, so it saves no request: hiding every
tab of another bound organisation still opens that organisation, reading its
credentials, to derive the tabs that are then left off.

### Where the board comes from

`antler tui` takes its board from the project that resolves where it is
started. **Where the sections come from, first match wins:**

1. The person's `config.json` `projects.<name>.tui.sections`: a personal override for one project.
2. The resolved project config's `tui.sections`.
3. The person's global `tui.sections`.
4. Nothing of yours: the Overview and the derived tabs.

**The same order applies to `refetchMinutes` and to `hide`, each chosen on its
own.** A layer that states only some of the three keys leaves the others to the
layers below it, so a project that sets only a timer still draws your own
sections. No list is ever merged with another: the first layer stating `hide`
supplies the whole list, and `"hide": []` is a layer stating "hide nothing
here", which stops a lower layer's list. The derived tabs come from the
project, not from a layer, and `hide` is applied to them last. Theme and mouse stay personal and global: how a
terminal looks is not a fact about a project.

With no project resolved where `antler tui` starts, layers 1 and 2 have nothing
to read, and the board is your own global one, or the Overview alone with none.

**Your override for one project** sits in the project's entry in your
`config.json`, beside its `roots` and `settings`, and takes the same keys
a project config's `tui` does (`sections`, `refetchMinutes`, `hide`):

```json
{
  "projects": {
    "example-project": {
      "tui": {
        "sections": [ { "title": "Mine here", "role": "issues", "issues": { "mine": true } } ],
        "refetchMinutes": 0
      }
    }
  }
}
```

- **`refetchMinutes` in either project layer is three answers, not two.**
  Absent means no opinion, and the next layer is asked. `0` means no timer in
  this project, which turns off a timer your global block sets. 5 to 1440 is
  the interval. Anything else is refused when `antler tui` starts, naming the
  layer it came from. Your global `tui.refetchMinutes` keeps its meaning:
  absent or `0` is off.
- **A malformed `projects.<name>.tui` stops only `antler tui`.** A value of
  the wrong type, or a key it does not take (`theme`, `mouse`, or a typo), is
  set aside, and every other command still runs, with a warning in `antler
  context --list`. `antler tui` started in that project refuses rather than
  fall through to a board you did not write: `projects.<name>.tui in your
  config.json is set aside, because <why>; antler tui refuses rather than draw
  a board you did not write -- fix it or remove it`. Another project's broken
  entry does not stop this one's. `"tui": null` states nothing and falls
  through.
- **`antler config set` refuses a `projects.<name>.tui` value `antler tui`
  would refuse**, as it does for your global block, and for every project's
  entry, not only the one resolved where you run it.

**A section from a project layer counts as written.** Somebody wrote it, so
one that cannot be expressed is refused when `antler tui` starts, by its
title, exactly like one in your global block. Only a derived tab is ever left off
silently, with its note under `?`.

**A refusal says where the board came from** when it was a project layer,
because the person reading it may not be the one who wrote it. It ends with
one more line:

```
  This board is from projects.example-project.tui in your config.json.
  This board is from project config <file>.
```

A refusal of your global block reads as it always did.

**`antler config` shows the board in force.** When a project layer supplies
`sections`, `refetchMinutes` or `hide`, `antler config` (and its `--json`) prints that
value under `tui` in place of your global one, as written; theme and mouse
are your own. Otherwise its output is unchanged.

**Switching project inside a running `antler tui` is not possible.** The board
is chosen once, at start: quit and start it again from another directory, or
with `--for`.

### Following position

**A section naming no project or repository means "wherever I am".** The
derived tabs already work this way, and it is the pattern for a personal
board that should follow position: put it in your global `tui.sections`, name
no `project` in an issues section and no `repos` in a code section, and each
one reads the project resolved where `antler tui` starts.

```json
{ "title": "Open PRs here", "role": "code", "code": { "state": "open" } }
```

A section naming a project or repositories reads exactly those, wherever you
start.

### Reading another organisation: `from`

**A section may name `from`**, an organisation the project binds (see
[A project binding several organisations](#a-project-binding-several-organisations)).
Its tab reads `<title> @<organisation>`.

**Without it the section reads the organisation acting this run.** That is
the project's primary, unless `--for` narrowed the run to another bound
organisation: then sections with no `from` read that organisation, exactly as
an unqualified command does under `--for`, and a section naming `from` the
primary reads the primary. The board itself does not change under `--for`. A
`from` naming the acting organisation is the same section as one with no
`from`.

**A `from` is checked in three places when `antler tui` starts, in this
order**, and each refusal stops the program by the section's title:

1. **Its shape**, with the rest of the section:
   - a character that is not printable: `tui section "Public reports" names
     a "from" holding a character that is not printable`;
   - a qualified name: `tui section "Public reports" names "from"
     "org:antler-public", which is qualified; "from" names an organisation
     only, so write "antler-public"`;
   - on a notifications section, which reads every bound organisation's
     watched items already: `tui section "Inbox" is a notifications section,
     which already reads the watched items of every organisation the project
     binds; it takes no "from"`.
2. **Against the project resolved here**, before any of that organisation's
   adapters are built or its credential is read, so a board in a cloned
   repository naming an organisation you have installed but the project does
   not bind cannot widen what `antler tui` reads:
   - not bound: `tui section "Public reports" reads from organisation
     antler-public, which project example-project does not bind; it binds
     example-org`;
   - bound but not resolving: `tui section "Public reports" reads from
     organisation antler-public, which does not resolve: <why>`;
   - no project resolved at all: `tui section "Public reports" reads from
     organisation antler-public, but no project is resolved here, so this run
     binds only example-org; "from" names an organisation the resolved
     project binds`.
3. **Against that organisation's own adapters**:
   - they cannot be built: `tui section "Public reports" reads from
     organisation antler-public, which antler tui cannot open: <why>`;
   - it does not fill the section's role: `tui section "Public PRs" needs the
     code role, which organisation antler-public does not fill`;
   - its sources cannot express the section: the section's usual refusal,
     which says "this organisation", followed by `Section "Public reports"
     reads from organisation antler-public, so "this organisation" above is
     antler-public.`

**A row a `from` section shows is that organisation's.** Opening it, `o`,
and every write on it go to that organisation's own server: a ref names its
source, and a row carries its source the way a typed ref does, so it acts
the way `antler <write> <source>:<ref>` does. A write there that does not
reach the primary prints the `target:` line, naming the organisation, its
source and its host, in the confirmation before you press `y`. A command
handed over for such a row ends in `--for <organisation>`, and so does one
for a row of a section with no `from` in a run `--for` narrowed away from
the primary, since a shell in the clone acts as the primary. A `from` section is
**not** read-only: `--read-only` is how to start `antler tui` with no write
on any row. `I` on a `from` tab creates in that tab's organisation; see
[docs/antler-tui.md](antler-tui.md#which-board-and-whose-rows).

## The `antler tui` theme

`tui.theme` restyles the terminal browser. It sits beside `tui.sections` in
your own config file, and for the same reason no profile, project entry or
`.antler.json` marker can supply one: how you want your terminal to look is a
fact about you.

```json
{
  "tui": {
    "theme": {
      "warn":  { "colour": "1" },
      "muted": { "colour": "8", "faint": false }
    }
  }
}
```

Each key is one of the browser's thirteen style names — `add`, `del`, `meta`,
`ok`, `warn`, `attention`, `muted`, `match`, `heading`, `error`, `dim`,
`accent`, `frame` — and
what each one draws is tabled in [docs/antler-tui.md](antler-tui.md#theme). The
names are the vocabulary; a theme restyles them and cannot add one.

- **An entry changes only what it states.** It takes `colour`, `bold` and
  `faint`; anything it leaves out keeps its built-in value, so recolouring
  `warn` keeps it bold, and `"bold": false` is how to say not bold. This is
  the rule a scoped layer follows everywhere else in this file, applied to one
  style.
- **A colour is an ANSI number from `0` to `15`, written plainly** (`"3"`, not
  `"03"`), or `""` for none. These are the colours your terminal's own theme
  defines, so a retheme keeps following it. Colour names, 256-colour numbers
  and hex values are refused rather than approximated.
- **A theme cannot drop a style.** One left with no colour, no bold and no
  faint would draw as plain text, and is refused; so is one both bold and
  faint.
- **When each mistake is caught.** A key an entry does not have — `color`,
  `italic` — is refused when the config loads, like any other malformed value
  here, and stops every `antler` command until it is fixed. An unknown style name
  or a colour outside the sixteen is the browser's own vocabulary, and is
  refused when `antler tui` starts, by the entry's name, before it takes over the
  screen.

`NO_COLOR` drops a theme's colours and keeps its emphasis, which is why the
built-in `warn` is bold as well as yellow.

## A second machine

`antler auth export` writes a passphrase-wrapped copy of the vault, and
`antler auth import` merges it in on the other machine. Copy the profile itself by
hand — it is an ordinary JSON file and carries no secret, only the
`credentialKey` names.

`antler context --export widgets.antler`, run inside a project, puts everything
`antler context` shows there in a single file instead: each organisation's
profile, repositories and tokens. `--for` picks another project or organisation. **That file is not
encrypted**, so anyone who has it can use the tokens: move it in a way you trust,
and delete it once it is imported. The command runs only at a terminal and never
replaces a file. `antler auth import` does not read it; it is for a program built
on `pkg/transfer`.
