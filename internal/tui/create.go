package tui

import (
	"context"
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// startPRCreate reads a template's defaults and then asks for the editor.
//
// It is a command, not a screen mutation: the reads are requests, so they run
// off the main loop, and the editor is opened by the model when needsTextMsg
// lands. opts is captured by value, never *model. --read-only never reaches
// here: handleAction refuses before a screen's onAction runs, so a refused
// write reads nothing.
func startPRCreate(opts Options, repo forge.RepoRef, source string) tea.Cmd {
	read := func() tea.Msg {
		var d create.PRDefaults
		if opts.PRCreateDefaults != nil {
			d = opts.PRCreateDefaults(context.Background(), repo, source)
		} else {
			d.Problems = []string{"the defaults: this build has no reader for them"}
		}
		return needsTextMsg{template: renderPRTemplate(repo, source, d), parse: prCreateParser(opts.Org, repo, source),
			draft: draftRef{org: opts.Org, action: "create", target: repo.String() + " " + source}}
	}
	return tea.Batch(say("reading the defaults for "+source+"..."), read)
}

// pickBranchToCreate is C anywhere a pull request is listed: a create starts
// from a branch, so it opens repo's branches with the instruction on the
// status line. The instruction is the screen's hint as well as a statusMsg --
// the message covers branches already cached, where no load lands to
// describe the screen, and the hint survives the load that does land.
func pickBranchToCreate(c *cache, opts Options, repo forge.RepoRef) tea.Cmd {
	const hint = "pick a branch, then C to create a pull request from it"
	s := branchesScreen(c, opts, repo)
	s.hint = hint
	return tea.Batch(push(s), say(hint))
}

// prCreateParser turns a saved template into the create it describes. The
// repository and the branch come from the row the create was started on,
// never from the buffer, and so does org: whose host the branch is on.
func prCreateParser(org string, repo forge.RepoRef, source string) func(string) (*writeSpec, error) {
	return func(raw string) (*writeSpec, error) {
		r, err := parsePRTemplate(raw)
		if err != nil || r == nil {
			return nil, err
		}
		r.Repo, r.Source = repo, source
		return &writeSpec{Action: "create", Title: "create from " + source, Repo: repo, PRCreate: r, Org: org}, nil
	}
}

// startIssueCreate reads an issue template's defaults and then asks for the
// editor, as startPRCreate does for a pull request. related is the issue the
// create was started from, or "" on a list. Like startPRCreate it captures
// opts by value, never *model, and --read-only never reaches it.
func startIssueCreate(opts Options, related string) tea.Cmd {
	project := issueCreateProject(related, opts.JiraProject)
	read := func() tea.Msg {
		var d create.IssueDefaults
		if opts.IssueCreateDefaults != nil {
			d = opts.IssueCreateDefaults(context.Background(), project)
		} else {
			d.Project = project
			d.Problems = []string{"the defaults: this build has no reader for them"}
		}
		// Started from an issue, the draft is that issue's; from a list,
		// the project's.
		target := project
		if related != "" {
			target = related
		}
		return needsTextMsg{template: renderIssueTemplate(d, related), parse: issueCreateParser(opts.Org),
			draft: draftRef{org: opts.Org, action: "create-issue", target: target}}
	}
	return tea.Batch(say("reading the issue types..."), read)
}

// issueCreateParser turns a saved issue template into the create it
// describes. Unlike a pull request's, everything an issue create needs is in
// the buffer: no row names a project, so the header is the only place it can
// come from. The organisation is the one exception -- a buffer cannot say
// whose tracker it is for -- so it comes from the screen I was pressed on.
func issueCreateParser(org string) func(string) (*writeSpec, error) {
	return func(raw string) (*writeSpec, error) {
		r, err := parseIssueTemplate(raw)
		if err != nil || r == nil {
			return nil, err
		}
		return &writeSpec{Action: "create-issue", Title: "create an issue in " + r.Project, IssueCreate: r, Org: org}, nil
	}
}

// jiraKey is a Jira issue key: a project key, a dash, a number.
var jiraKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[0-9]+$`)

// issueCreateProject is the project the issue related is in, else fallback.
// An issue's own screen names its project in its key, while the configured
// project may be empty -- an organisation with several projects has none --
// or another one, and defaults read for it would open a template for a
// project the person was not looking at.
func issueCreateProject(related, fallback string) string {
	if repo, _, ok := strings.Cut(related, "#"); ok && repo != "" {
		return repo
	}
	if jiraKey.MatchString(related) {
		return related[:strings.LastIndex(related, "-")]
	}
	return fallback
}
