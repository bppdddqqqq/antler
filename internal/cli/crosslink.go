package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// `antler pr <id> --issue` and `antler issue <KEY> --pr` answer the link between a
// pull request and its ticket from NAMES, not from a server-side relation.
// Neither model carries one, and the two integrations that could (Bitbucket's
// Jira panel, Jira's dev-status) exist on one host pairing each, the second
// undocumented. The branch and title convention holds on every host, and the
// tooling that creates branches from tickets enforces it.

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
	keys := pkgclient.PRIssueKeys(*pr, env.issueKeyPrefixes())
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
			if pkgclient.PRMentionsIssue(pr, key) {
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
