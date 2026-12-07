# Configuration: the reasoning behind the reference

`docs/configuration.md` states the rules a profile, a project config and a
pack follow. Where a rule's reason is longer than a clause, it lives here,
under the reference's own section names, so the reference reads as rules and
a contributor still finds why.

## The profile's own keys, and the source fields

**`confidential`, `public` and `sharedDomain` exist for the boundary
scanner** (`TestNoCompanySpecificValueInGoSource`, `pkg/config`) and the
public tree's term scan (`dev/term-scan.sh`), which derive their search terms
only from confidential profiles. A personal
profile's host is `github.com`, which appears in every import line in the
repository; deriving a term from it would make the scanner fire on everything
and be switched off. So:

- `confidential: true` marks a profile whose values must never reach Go
  source or any other file of the public tree, and `antler setup` writes it
  on every workspace.
- `public: true` says a host names nobody as a whole -- `gitlab.com`,
  `api.github.com` -- and keeps it out of the terms. Its one runtime use is the
  hint an unreachable host is reported with (`transport.NetworkHint`): a
  public host is on the internet, so a VPN is the wrong first question there.
- `sharedDomain` names the multi-tenant domain an organisation's host sits
  under (`atlassian.net`). It is not `public`: `acme.atlassian.net` names the
  organisation and must stay a term, but deriving the suffix `atlassian.net`
  as one would fire on every ordinary comment about Atlassian Cloud.

**`version` drives nothing.** Behaviour comes from the contract, truth from
the server; a version that steered a request path would be behaviour no
offline test could grade, and `go test ./...` runs with no network.

## `ci` on GitHub

**Why a second source.** A source resolves to one contract, and the
registry's rule is that a contract does not serve roles from two places, so
`github-actions-saas-v3` cannot ride on the code role's `github-saas-v3`
source. The second source costs one JSON object, and because it shares the
credential key on the same host, the token, its sign-in check and its host
binding are the code role's own.

## Setup and the ci role

**Why the builds question is its own, after the product list.** A workspace
has one `ci` role, and GitHub Actions can fill it only beside GitHub (it rides
GitHub's host and credential). Offering "Jenkins" and "GitHub Actions" as two
more products in the list would let a person pick a pair `setup.Roles`
refuses; asking separately, with Actions offered only when GitHub was chosen,
leaves no invalid answer to reject.

**Why `jenkins.repos` is carried raw and never asked.** It maps a code
repository to two multibranch job paths, which only someone who knows the
server's layout can write, and a wrong one is a silent empty answer rather
than an error. Setup keeps the value exactly as the profile holds it, so a
rewrite for another reason loses nothing.

**Why switching CI is refused until a drop.** Replacing Jenkins with Actions
in one step would discard a hand-written `jenkins.repos` as a side effect of
an edit that never named it. Requiring `--drop jenkins` first means it is
lost only by an action someone spelled out.

**Why Jenkins is detected through `/whoAmI/api/json`.** Measured on two
servers (2026-12-07): a company Jenkins behind an SSO realm answers `/` and
`/api/json` with a 403 and a redirect to its sign-in page, but answers
`/whoAmI/api/json` anonymously with a JSON `_class` of
`hudson.security.WhoAmI`, even with anonymous read off. ci.jenkins.io's Apache
proxy answers every `/api/json` path with a static `{}`, which a JSON body
cannot tell from anything else, so it lands on `ask` rather than `found`. The
`_class` is what decides. A folder kind
`jenkins.branch.OrganizationFolder` (which the root listing reports as a
folder) is taken from the branch-api plugin's class name and not measured: no
server measured had one.

**Why the Actions check never reads a stored token.** Setup checks one
repository's workflows only with a token typed in this run, which is in
memory and was just signed in with. A stored token would mean setup reading
the vault to probe a host on its own initiative, which the credential rules
rule out; with none typed it prints the permissions note instead, and
connects Actions anyway.

## Schema versions

**What an older `antler` does with a newer minor**, kept for anyone reading a
pack written for a newer schema with an older build:

- **3.2's `extends`.** An `antler` that reads only up to 3.1 loads a `"3.2"`
  profile as a higher minor and drops `extends` with a warning, then judges
  each organisation without it: an entry with only `extends` declares nothing
  there and the **whole profile is refused** (a pack carrying it is skipped
  whole); one with `extends` and `defaults` but no roles becomes an overlay
  on an organisation nothing declares; one with roles of its own loads with
  only those. And an entry declaring `trace: "tracked"` that extends a `none`
  parent **reads as `tracked`** there, because that `antler` cannot see the
  parent -- the one way an older build is less strict than a newer one. A
  pack carrying such an entry declares `"requires": {"schema": "3.2"}`, so an
  older `antler` refuses the pack rather than loading it.
- **3.3's `also`.** One that reads only up to 3.2 drops `also` with a warning
  (`ignoring organisations.also -- this antler binds only "primary"`) and
  binds the primary alone: the safe direction, since the primary answers and
  takes every write anyway.
- **3.4's `tui` and 3.7's `tui.hide`.** Ignored with the higher-minor
  warning, so the older build draws your own board, or shows the tab: the
  safe direction.
- **3.6's `ci` role.** An `antler` that reads only up to 3.5 refuses a
  profile naming the role (`names unknown role "ci"`), so the whole
  organisation is lost to it, not just CI. A build that knows `roleSince`
  drops a role it does not know from a higher-minor document with a warning
  instead; one that predates it does not.

**The integer spelling is lenient** because a profile written before minors
existed was never key-checked, so an installed copy can carry a key nothing
reads any more. Refusing it would stop every command, the `antler profile
import` that fixes it included.

## Packs

**A pack's project may name as its primary only an organisation the pack
declares** because a project's roots are where `./install.sh` enables the
primary's `org-<organisation>` plugin, and an organisation's own pack decides
what loads in its clones; another pack may not choose them. A project of the
person's own that binds another pack's organisation belongs in
`~/.config/antler/projects/`, which the person wrote. The same reasoning is
why `also` binds another pack's organisation for reads only, and why a
project's own skills come only from the pack that declares its primary.

## One credential, the host it was stored for

The credential-key rule ("one credential key, one host") is about
configuration, and is reported rather than enforced at load so no existing
setup stops working. What actually stops a token is the vault recording, beside
each secret, the host it was stored for, and `transport.New` refusing any
credential whose host is not the one it sends to. That closes every route an
environment variable had to a credential: `$XDG_CONFIG_HOME` moving the whole
configuration directory, `$ANTLER_CONFIG`, and a profile on
`$ANTLER_PROFILE_PATH` claiming a key nothing loaded claims (one left in the
vault by `antler profile remove` or `antler pack remove`).

A credential stored before the binding records no host. It is judged against
the configuration under the account's own home with every variable ignored
(`config.TrustedCredentialHosts`), and bound on its first use there, so
nothing has to be done about it and no variable can steer its first binding.
`antler auth setup` leaves a credential bound to another host alone rather
than re-prompting, because the host it would bind to comes from the
configuration loaded now, which a variable may have redirected.

## Where a project key belongs

**`antler setup` writes the project as the organisation's default**, never a
project config and never `defaultProject`. A project config applies only when
selected -- by `roots`, which a person who is not a developer has none of, or
by `defaultProject` -- and `defaultProject` is resolution rule 5, which
outranks `defaultOrganisation` (rule 6), so it would silently override every
later `antler setup default`. A setup workspace is the "effectively one
project" case, where an organisation-level default is correct.
