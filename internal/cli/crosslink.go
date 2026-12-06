package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// `antler pr <id> --issue` and `antler issue <KEY> --pr` answer the link between a
// pull request and its ticket from NAMES, not from a server-side relation.
// Neither model carries one, and the two integrations that could (Bitbucket's
// Jira panel, Jira's dev-status) exist on one host pairing each, the second
// undocumented. The branch and title convention holds on every host, and the
// tooling that creates branches from tickets enforces it.

// issueKeyCandidateRe finds what could be a ticket key inside a branch name or
// a title. It is jiraKeyRe unanchored and case-sensitive: a lower-cased match
// would read `release-2` as the ticket RELEASE-2.
//
// The edges are checked by issueKeysIn rather than with \b, because Go counts
// `_` as a word character: `\b` would refuse `feature/PROJ-12_fix`, the
// convention's own underscore spelling. RE2 has no lookaround, and a pattern
// that consumed the edge characters would swallow the `-` between
// `PROJ-3-PROJ-4` and lose the second key.
var issueKeyCandidateRe = regexp.MustCompile(`[A-Z][A-Z0-9_]*-\d+`)

// issueKeysIn returns each distinct key in s, in the order they appear. A
// candidate touching a letter or a digit on either side is part of a longer
// word (`xPROJ-1`, `PROJ-12x`) and is not one; `_`, `/`, `-` and the rest are
// separators.
func issueKeysIn(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, loc := range issueKeyCandidateRe.FindAllStringIndex(s, -1) {
		if loc[0] > 0 && isAlnum(s[loc[0]-1]) || loc[1] < len(s) && isAlnum(s[loc[1]]) {
			continue
		}
		if k := s[loc[0]:loc[1]]; !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// keysWithPrefix keeps the keys whose project part is one of prefixes. The
// shape alone cannot tell a ticket from `UTF-8`, `CVE-2024` or `AES-256`, so
// the organisation's own project keys decide. No prefixes configured keeps
// every key: an organisation that has declared none gets the shape match
// rather than an answer that is always empty.
func keysWithPrefix(keys, prefixes []string) []string {
	if len(prefixes) == 0 {
		return keys
	}
	var out []string
	for _, k := range keys {
		project := k[:strings.LastIndex(k, "-")]
		if slices.Contains(prefixes, project) {
			out = append(out, k)
		}
	}
	return out
}

// prIssueKeys is the pull request's ticket: the keys its source branch names,
// else the keys its title names. The branch wins because it is what the
// tooling generated from the ticket; a title is typed by hand and may mention
// a related ticket as well. Each side is filtered before it is chosen, so a
// branch naming only `UTF-8` still falls back to the title's real key.
func prIssueKeys(pr forge.PullRequest, prefixes []string) []string {
	if keys := keysWithPrefix(issueKeysIn(pr.Source.Display), prefixes); len(keys) > 0 {
		return keys
	}
	return keysWithPrefix(issueKeysIn(pr.Title), prefixes)
}

// issueKeyPrefixes is every project key a ticket here can carry: the issues
// role's `issueKeyPrefixes` setting, for the projects whose tickets name
// branches without being a project `antler issues` lists, plus every project key
// the organisation registers.
func (e *Env) issueKeyPrefixes() []string {
	out := e.Cfg.Eff.Strings(e.settingSection(config.RoleIssues), "issueKeyPrefixes")
	for _, p := range e.jiraProjects("") {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// refuseNonJiraKeys refuses both lookups by name where the issues role is not
// Jira. A GitLab or GitHub issue is `#12` within a repository, and a branch
// carrying `12` says nothing a key shape can read. With no issues role
// resolved there is nothing to refuse for, and the shape match stands.
func refuseNonJiraKeys(env *Env, cmd string) error {
	if s, err := env.source(config.RoleIssues); err == nil && s.Kind != "jira" {
		return fmt.Errorf("%s reads Jira keys like PROJ-123 from branch names and titles; the issues role here is %s, whose issues have no such key", cmd, s.Kind)
	}
	return nil
}

// prMentionsIssue reports whether key is among the pull request's keys by the
// same rule, so the two directions cannot disagree about one pull request.
// Both the branch and the title are read here, though: asking from the
// ticket's side, a title naming it is still a pull request about it.
func prMentionsIssue(pr forge.PullRequest, key string) bool {
	for _, s := range []string{pr.Source.Display, pr.Title} {
		for _, k := range issueKeysIn(s) {
			if k == key {
				return true
			}
		}
	}
	return false
}

// refuseRawForLookup: --json-raw promises the server's own document, and a
// lookup derived from names has none to hand back.
func refuseRawForLookup(env *Env, cmd string) error {
	if _, raw := env.jsonMode(); raw {
		return fmt.Errorf("%s has no server payload for --json-raw; use --json", cmd)
	}
	return nil
}

// prIssueJSON is `pr --issue --json`.
type prIssueJSON struct {
	PR     int64    `json:"pr"`
	Issues []string `json:"issues"`
}

// runPRIssue prints the key of the ticket a pull request is for, one per
// line, and refuses by name when the branch and the title name none.
func runPRIssue(ctx context.Context, env *Env, c forge.Code, repo forge.RepoRef, id string) error {
	if err := refuseRawForLookup(env, "pr --issue"); err != nil {
		return err
	}
	if err := refuseNonJiraKeys(env, "pr --issue"); err != nil {
		return err
	}
	pr, _, err := c.PR(ctx, repo, id, false)
	if err != nil {
		return err
	}
	keys := prIssueKeys(*pr, env.issueKeyPrefixes())
	if keys == nil {
		keys = []string{}
	}
	asJSON, _ := env.jsonMode()
	if handled, err := render.Emit(env.Stdout, prIssueJSON{PR: pr.ID, Issues: keys}, asJSON); handled {
		return err
	}
	if len(keys) == 0 {
		return fmt.Errorf("PR #%d names no issue key in its branch %q or its title%s", pr.ID, render.Line(pr.Source.Display), prefixNote(env.issueKeyPrefixes()))
	}
	for _, k := range keys {
		fmt.Fprintln(env.Stdout, k)
	}
	return nil
}

// prefixNote says which projects counted, so a refusal over a key from an
// unlisted project reads as that rather than as a branch naming nothing.
func prefixNote(prefixes []string) string {
	if len(prefixes) == 0 {
		return ""
	}
	return " (only keys of " + strings.Join(prefixes, ", ") + " count; add a project to issueKeyPrefixes to count its keys)"
}

// issuePRLimit is how many pull requests per repository `issue --pr` reads,
// newest first. A ticket's pull request is almost always recent, and every
// further page is another request against a shared host.
const issuePRLimit = 100

// runIssuePRs prints the id of every pull request, in any state, whose branch
// or title names key. With one repository searched a line is the bare id;
// with several it is `<repo> <id>`, since an id alone would not say where.
func runIssuePRs(ctx context.Context, env *Env, flags flagLookup, key string) error {
	if err := refuseRawForLookup(env, "issue --pr"); err != nil {
		return err
	}
	if err := refuseNonJiraKeys(env, "issue --pr"); err != nil {
		return err
	}
	if !jiraKeyRe.MatchString(key) {
		return fmt.Errorf("--pr looks for a key like PROJ-123 in branch names and titles; %q is not one", key)
	}
	repos, err := env.bbRepos(flags)
	if err != nil {
		return err
	}
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	collected := map[string][]forge.PullRequest{}
	total := 0
	for _, repo := range repos {
		// codeRepoRefForRepo's refusal points at --project, which `issue`
		// does not declare: MCP reserves a tool's "project" argument for
		// --for, so the flag would arrive twice. A qualified --repo is the
		// spelling this command takes instead.
		if !strings.Contains(repo, "/") && env.bbProject("") == "" {
			return fmt.Errorf("repo %q needs a project; set one in %s or pass --repo PROJECT/%s", repo, config.Path(), repo)
		}
		ref, err := env.codeRepoRefForRepo(flags, repo)
		if err != nil {
			return err
		}
		prs, err := c.PRs(ctx, ref, forge.PRFilter{State: "all", Limit: issuePRLimit})
		if err != nil {
			return err
		}
		matched := []forge.PullRequest{}
		for _, pr := range prs {
			if prMentionsIssue(pr, key) {
				matched = append(matched, pr)
			}
		}
		collected[repo] = matched
		total += len(matched)
	}
	asJSON, _ := env.jsonMode()
	if handled, err := render.Emit(env.Stdout, prsByRepo{repos: repos, collected: collected}, asJSON); handled {
		return err
	}
	if total == 0 {
		return fmt.Errorf("no pull request among the newest %d per repo names %s in its branch or title", issuePRLimit, key)
	}
	for _, repo := range repos {
		for _, pr := range collected[repo] {
			id := strconv.FormatInt(pr.ID, 10)
			if len(repos) > 1 {
				id = repo + " " + id
			}
			fmt.Fprintln(env.Stdout, id)
		}
	}
	return nil
}
