Read this when the person has no workspace yet or wants another server connected, when a credential or token is the problem, or when a project binds several organisations.

# Setup, credentials and organisations

The person-facing pages, in antler's repository, are `docs/getting-started.md`
(one workspace through `antler setup`, what it writes, `--for`) and
`docs/configuration.md` (the profile format, the resolution rules, packs). Point
the person there; what follows is what you may do for them.

## Setting antler up for someone

When the person has no workspace yet, or wants another server connected, you
can do everything except the token. **Never run bare `antler setup`**: it is a
wizard that asks questions at a terminal, refuses without one, and is not
an MCP tool; running it from here only hangs or fails. Use the flag commands
instead, in this order:

1. **Ask what they use**: Jira, Confluence, GitHub, GitLab or Bitbucket Data
   Center, and each one's address as it appears in their browser. GitHub
   Enterprise Server and Bitbucket Cloud are not supported. Never invent an
   address, and never use `your-site.atlassian.net`, which is an example's
   placeholder and refused. No token is asked for while a source names an
   example's placeholder (`your-site.atlassian.net`, a host under
   `example.com`): `auth add` refuses, naming the `antler setup edit <name>
   --<product> <your site>` that replaces it, and that is the next step.
   For builds, ask whether the team runs them on Jenkins (an address) or on
   GitHub Actions (only beside GitHub; it reads with the GitHub token).
   `antler setup detect jenkins <address>` recognises a Jenkins; `setup add`
   takes `--jenkins <address>`, `--jenkins-folder <name>` (repeatable) or
   `--actions`, and `setup edit --drop jenkins|actions` must precede a switch
   between the two. `jenkins.repos` is never asked: it is a hand edit
   (`docs/configuration.md`).
2. **`antler setup detect <product> <address>`** is a read that asks the server,
   without signing in, whether it is Cloud or Data Center. It is not an MCP
   tool: run it in the shell, where the person is asked first (the write guard
   never approves it outright, since it probes whatever host and port it is
   given). `found` and `ask` exit 0; anything else says why.
3. **`antler setup add <name> --jira <address> ... --dry-run`** and show the
   person what it prints: the profile, its sources, `defaultOrganisation`
   if it would be set, and the steps that would follow the write (`[dry-run]
   after the write: next: antler auth add ...`). Without a terminal a dry run asks
   no server, so a Jira or Confluence source's deployment reads `detected when
   written` unless you pass `--deployment cloud|dc` (from `setup detect`'s
   answer). Then the real `antler setup add` (without `--dry-run`), queued or with
   their go-ahead; do not pass `--yes` for them before they have seen that
   summary. `setup edit`, `setup remove` and `setup default` work the same way.
4. **The token is theirs.** There is no token flag and no environment
   variable. Tell them to run `! antler auth add <source> [--account <email>]`
   in their own prompt (the `!` runs it in this session; if it says it needs a
   terminal, a separate terminal window does), then `antler auth test` and
   `antler mine`. `setup add` prints the exact `antler auth add` line to use.

What the setup verbs write:

- `setup add <name>` writes one profile under `~/.config/antler/profiles/` for the
  Jira, Confluence, GitHub, GitLab, Bitbucket or CI (Jenkins, or GitHub Actions) named by its flags, and
  `defaultOrganisation` for the first one (or with `--default`). It asks a Jira or
  Confluence server anonymously which deployment it is unless `--deployment
  cloud|dc` says, prints every file and key before writing, and writes no
  credential.
- `setup edit <name>` changes such a workspace — an address, a product added or
  dropped (`--drop`), the Jira project, the repositories — the same way, and
  refuses, leaving the file alone, any profile it cannot read back without loss
  (more than one organisation, a `projects` block, a key it does not model, a
  pack's or `$ANTLER_PROFILE_PATH`'s profile).
- `setup remove <name>` deletes a workspace's profile and never its token, naming
  the `antler auth remove` step instead; it refuses the default workspace unless
  `--default <other>` or `--no-default` says what replaces it.
- `setup default <name>` sets `defaultOrganisation` in
  `~/.config/antler/config.json` to an installed organisation, and nothing else.

## Credentials

Every `antler auth` verb that takes a secret **prompts for it**. There is no
`--token` flag and no environment variable, so an agent cannot supply one and
should not try: `auth add` and `auth setup` prompt with echo off and refuse
outright when stdin is not a terminal. Ask the user to run them.

- `antler auth add <source>` prompts for a token and stores it in the credential
  vault; `antler auth remove <source>` deletes one.
- `antler auth setup` prompts for whichever credentials are missing — for the
  resolved organisation's by default, `--all` for every configured profile's.
- `antler auth migrate` copies credentials out of the OS credential store into
  the vault and never deletes; only `--prune` deletes, and it refuses without
  `--verify` in the same run.
- `antler auth export -o <path>` writes a passphrase-wrapped copy of the vault
  (safe to run); `antler auth import <path>` merges such a copy back in.
- `antler context --export <path>` writes the project's tokens to a file
  **unencrypted**. **Never run this**, and never read such a file: it refuses
  without a terminal, and the person runs it themselves.
- `antler auth list` says where each credential is stored and `antler auth test`
  checks it against its server — both scoped to the resolved organisation, both
  also taking `--all`, both reads, and neither ever prints a credential. They are
  safe to run when you need to know whether authentication is set up.

**A credential is sent only to the host it was stored for.** A refusal saying a
credential `is bound to` one host and the request is for another, or that it
`records no host` and your configuration does not give it this one, sent
nothing — usually an environment variable (`$XDG_CONFIG_HOME`,
`$ANTLER_CONFIG`, `$ANTLER_PROFILE_PATH`) pointed `antler` at a configuration
naming another host. Do not change variables or configuration to get past it;
tell the user, who can store the credential for that host if it is right:
`antler auth setup` for one that records no host, and `antler auth add
<source>` or `antler auth setup --force` for one bound elsewhere (plain `auth
setup` leaves those alone).

Reissue an expired or revoked token in the browser, then store it again with
`antler auth add <source>`:

- Jira / Confluence Data Center: profile menu → Personal Access Tokens
- Jira / Confluence Cloud: an API token from the Atlassian account's security
  settings, with the account e-mail as `--account`
- Bitbucket Data Center: `https://<code-host>/plugins/servlet/access-tokens/manage`
- GitHub and GitLab: a personal access token from the account's own settings

The service name each source's credential is stored under is its
`credentialKey` in `antler context --list --json`; read it there rather than
guessing.

## Profiles, packs and configuration

Which organisations, sources and projects exist is installed configuration, not
part of the binary: `antler profile list`, `antler profile show <name>`, `antler
pack list` and `antler context --list` read it. `profile import`, `profile remove`,
the `pack` verbs and `config set`/`config unset` change it, so run them only when
the user asked (references/writes.md, "The local writes, in detail").

## When a project binds several organisations

`antler context` prints a `bound` line when the project in this directory
binds more than one organisation. The one marked `(primary)` answers every
unqualified command and takes every write; the others are read only when a
command names them. Nothing changes for a project that binds one.

- **A bare key may be refused.** When two bound trackers could both claim it
  (`42`, `#42`), or only a non-primary one could, `antler` refuses and prints
  every candidate ref, one per line, with its organisation. Read the list and
  pass the ref the user meant (`antler issue <source>:#42`), or narrow the
  run with `--for <organisation>`. **Never guess:** if the conversation does
  not say which one, ask.
- **A write to anything but the primary needs a ref or `--for`**, and prints
  a `target: organisation <organisation> (source <source> at <host>), not
  ...'s primary <organisation>` line before it asks or sends. Read it before
  `--yes`: it names the server the write reaches. If that is not the one the
  user asked for, stop.
- **Read across with `--all-orgs`** on `issues`, `mine`, `pr list` and `log`.
  Each organisation gets its own block, primary first, and rows carry refs
  instead of bare keys -- pass one back exactly as printed. It is a read. One
  organisation failing does not hide the others' blocks, but the exit code is
  non-zero; an organisation that fills no role the command reads, or whose
  source and scope an earlier block already read, is skipped and leaves the
  exit code alone.
  It is refused with `--json-raw`, under a `--for` that narrowed the run to
  another organisation, and with `--repo`, `--project`, `--assignee` or
  `--reviewer`, which would send one server's names to every host: scope
  with `--for <organisation>` instead.
- **A link between two organisations' issues is refused**: no tracker stores
  a link to another server's issue. Mention the other issue in a comment
  instead.
