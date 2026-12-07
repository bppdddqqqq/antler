# Getting started: one workspace

This is the page to read before [the configuration reference](configuration.md).
It takes you from an installed `antler` (see the [README](../README.md#install))
to one working **workspace**: one profile, the servers in it, and a token for
each. Everything past that -- a second organisation, packs, project configs,
the browser's dashboard -- is in the reference.

## The three things antler needs

| Thing | What it is | Where it lives |
|---|---|---|
| a **profile** | one JSON file that declares your servers and an organisation using them | `~/.config/antler/profiles/<name>.json` |
| a **source** per server | inside the profile: its kind (`jira`, `github`, ...), its host, and the name of its credential | the profile |
| a **credential** per source | the token itself, stored encrypted and bound to the one host it was typed for | `~/.config/antler/credentials.enc`, whose key is in your OS credential store |

The profile's **organisation** says which source answers each **role** --
`issues`, `code`, `wiki`, `ci` -- and every command addresses a role, never a
host: `antler mine` asks whatever fills `issues`, `antler pr list` whatever
fills `code`.

## Write it with `antler setup`

In a real terminal (it asks questions, and refuses without one):

```sh
antler setup
```

It asks, a question at a time:

1. **What you use** -- Jira, Confluence, GitHub (github.com), GitLab
   (gitlab.com), GitLab on your company's own server, Bitbucket (your
   company's own server). Type the numbers. Jenkins and GitHub Actions are
   not on this list: the next question asks about them, and if Jenkins is
   all you use, press Enter here. GitHub Enterprise Server and Bitbucket
   Cloud are not supported, and `antler setup` says so.
2. **What runs your builds** -- Jenkins, or "GitHub Actions (experimental)"
   (offered only when you chose GitHub), or neither. antler recognises a
   Jenkins at its address without signing in, asks for your Jenkins user id
   (shown at `https://<your jenkins>/me/`) and an API token (from
   `/me/security`), and once signed in offers the folders at its root to list
   by number, or asks you to type their names. GitHub Actions needs no
   address: it reads with your GitHub token, which setup says must carry the
   Actions, Contents, Pull requests and Metadata permissions, and, when you
   type the token in this run, checks one repository's workflows with it.
3. **Each one's address** -- paste whatever is in your browser's address bar
   (github.com and gitlab.com are not asked). antler asks the server, without
   signing in, which product and deployment answers there: Atlassian Cloud or
   your own server. When it cannot tell, it asks you.
4. **A token for each server** -- after naming the page where that server
   issues one. On Atlassian Cloud it asks for your account email first, since
   Cloud signs in with email and token together. The token is typed with echo
   off, signed in with while it is still only in memory, and asked for again
   if the server refuses it. Press Enter to skip one; `antler auth add` stores
   it later. What a token may do is set where it is made, by the vendor's
   rules (antler does not measure them): a Jira or Confluence Data Center
   personal access token carries your account's own rights; a Bitbucket
   HTTP access token, the project and repository permission chosen for it --
   read for antler's reads, one that allows each write you make; a GitLab
   personal access token, the scopes chosen for it -- `read_api` to read,
   `api` to write; a GitHub token, the repositories and permissions the
   [README](../README.md#github) names.
5. **Your Jira project and your repositories** -- picked from a numbered list
   where the sign-in could read one (Jira's projects, your GitHub
   repositories), or typed.
6. **A name** for the workspace -- the site's, suggested.
7. **One preview, and one yes** -- every file it will write and every token it
   will store. Nothing is written before that yes.

What it writes is an ordinary profile, the same format the reference teaches
you to write by hand. For Jira Cloud at `acme.atlassian.net` with the project
`ACME`, named `acme`:

```json
{
  "schema": "3.7",
  "name": "acme",
  "confidential": true,
  "description": "Made by antler setup: Jira on Atlassian Cloud.",
  "sources": {
    "acme-jira": {
      "kind": "jira",
      "host": "acme.atlassian.net",
      "credentialKey": "acme-atlassian-net",
      "contract": "jira-cloud",
      "sharedDomain": "atlassian.net"
    }
  },
  "organisations": {
    "acme": {
      "roles": {
        "issues": "acme-jira"
      },
      "defaults": {
        "jira": {
          "project": "ACME"
        }
      }
    }
  }
}
```

- **One source**, `acme-jira`: a Jira, at that host, held to the `jira-cloud`
  contract (which API it speaks), whose token is stored under the credential
  key `acme-atlassian-net` -- the host with its dots as dashes, so Jira and
  Confluence on one Cloud site share one token.
- **One organisation**, `acme`, whose `issues` role is that source, and whose
  default Jira project is `ACME`.
- **One credential**, in the vault under `acme-atlassian-net`, bound to
  `https://acme.atlassian.net`: antler refuses to send it anywhere else.

Choosing Jenkins or GitHub Actions adds one more source and the `ci` role
that names it: a `jenkins` section (`folders`) for Jenkins, or, for Actions,
a second GitHub source on the same token that fills `ci` and reads the
workspace's GitHub repositories. A workspace runs its builds on
one of them: to switch, `antler setup edit <name> --drop jenkins` (or `--drop
actions`) first. `jenkins.repos`, which joins a pull request to its builds,
is never asked; write it by hand, and setup keeps it.

The first workspace also becomes your default: `antler setup` writes
`"defaultOrganisation": "acme"` into `~/.config/antler/config.json`.

It ends with the first command worth running in what it wrote, such as
`Try: antler mine`. Run `antler setup` again later for a menu: add a
workspace, start from an example profile, import a profile file, edit one,
delete one, make one the default, or test a sign-in.

**Without a terminal, or from an agent**, the same engine is a set of flag
commands that show what they would write and take `--dry-run`:

```sh
antler setup add acme --jira acme.atlassian.net --project ACME --dry-run
antler auth add acme-jira --account you@example.com     # the token, typed by you, at a terminal
```

`antler setup add --help` lists every product flag. A token is never a flag,
an argument or an environment variable: `antler auth add` asks for it with
echo off.

## Check it

```sh
antler whoami          # every credential against its server, and the active configuration
antler context         # which organisation resolved, and why
antler mine            # the first read: your open issues
```

`antler context` names the organisation, the rule that chose it, and each
role's source:

```
  project       -
  organisation  acme
  because       config default organisation

  issues   acme-jira      acme.atlassian.net               jira
```

`antler auth list` shows each credential, the host it is bound to and who it
signs in as; `antler auth test` checks them against their servers.

## More than one organisation: `--for`

With one workspace installed, antler acts for it. Once there are two, a
command has to know which one you mean, and antler refuses rather than guess
-- writing to the wrong company's Jira is not a mistake you can take back.
Say it once, or per command:

```sh
antler setup default acme          # acme is the one antler acts for (defaultOrganisation)
antler --for other mine            # this one command acts for other
```

`--for` takes an organisation or a project, and `antler context` always says
which won and why. The full order antler picks in is in the reference,
[Which organisation antler picks](configuration.md#which-organisation-antler-picks).

## What `doctor.sh` tells you

From a checkout, `./doctor.sh` checks the whole install: the binary, the
skills and plugin, the hooks, the shell completions, your profiles and packs,
each credential, and whether each host answers. Every line is one of:

| Mark | Means |
|---|---|
| `ok` | as it should be |
| `info` | worth knowing; nothing to do |
| `warn` | something to fix; the hint under it says how |
| `FAIL` | broken; the hint under it says how |
| `skip` | not checked (`--offline` skips the host probes) |

Its last line is the verdict:

- `Everything checks out.`
- `Toolchain usable, N warning(s).` -- nothing that stops a real call.
- `Installed, but not usable yet -- N warning(s) above block real calls (...)`
  -- a missing token, or a host that does not answer, named by section.
- `N problem(s) and N warning(s). See the hints above.` -- and it exits
  non-zero.

`./doctor.sh --offline` skips the host probes, for when you are away from a
company network. An install without a checkout (Homebrew, a release archive,
`go install`) has no `doctor.sh`; `antler whoami` and `antler context` are its
checks.

## Where next

- [Writing a profile by hand](configuration.md#setting-up-your-own-organisation),
  or starting from one of `examples/profiles/`.
- [CI: Jenkins, or GitHub Actions](configuration.md#the-ci-role-and-the-jenkins-section),
  which `antler setup` writes (the `jenkins.repos` mapping stays by hand).
- [Packs](configuration.md#packs): an organisation's profiles and skills,
  installed and updated as one.
- [Project configs](configuration.md#project-configs): a project's own
  repositories and project key, inside an organisation.
- [The terminal browser](antler-tui.md), and its
  [dashboard](configuration.md#the-antler-tui-dashboard).
- [The command reference](antler.md).
