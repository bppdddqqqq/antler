# Security policy

## Reporting a vulnerability

Report it privately, through GitHub's private vulnerability reporting on
[github.com/bppdddqqqq/antler](https://github.com/bppdddqqqq/antler): the
**Security** tab, then **Report a vulnerability**. The report and the
discussion that follows stay private until a fix is released.

Please do not open a public issue or pull request for a vulnerability, and do
not test one against a server you do not own.

A useful report says:

- the version (`antler --version`) and how it was installed;
- the kind of host involved (Jira Data Center or Cloud, Confluence, Bitbucket
  Data Center, GitLab, GitHub, Jenkins), if any;
- what an attacker controls, what they gain, and the steps to show it — with a
  `--dry-run` where a write is involved.

Leave out every token, host name, project key, login and any text from a real
ticket, pull request or page; a placeholder (`example.com`, `PROJ-1`) is enough.

Only the latest release receives fixes.

## Scope

Antler acts on shared servers for a person, and an agent may drive it. The
promises below are what a report is most useful against; a way around any of
them is in scope.

- **The write gate.** Every command that changes a server asks first, refuses
  to without a terminal unless given `--yes`, and with `--dry-run` sends
  nothing. A change that reaches a server without that is a vulnerability.
- **Credentials.** A credential is stored encrypted in antler's vault, never on
  a command line, in an environment variable, a log or the output, and is sent
  only to the host it was stored for — a redirect to another host drops it. A
  credential that leaks, or that reaches another host, is in scope.
- **The write guard** (`antler __guard`, behind `hooks/antler-write-guard`).
  It stands between a coding agent and antler's writes: a command line an
  agent can run that writes to a server without the guard asking the person
  is in scope.
- **The write queue** (the Claude Code plugin's mod under `mod/`). A write an
  agent queues is sent only after the person approves it, once, and exactly
  as approved; anything else is in scope.
- **Untrusted input.** Text from a server cannot drive the terminal (escape
  sequences), and a repository's own committed `.antler/project.json` or
  marker cannot name hosts or credentials or move trust. A way around either
  is in scope.

Out of scope: vulnerabilities in the servers themselves (report those to their
vendors); what a token is allowed to do on its server; and an attacker who
already controls the person's account, shell or configuration directory.
