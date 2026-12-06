package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/state"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// jiraSortNames is the sorts a listing can take; the builders live in
// pkg/client and this keeps the call sites' name.
func jiraSortNames() []string { return pkgclient.JiraSortNames() }

// jiraSortClause renders pkg/client's typed refusal in the sentence the
// command line has always printed, with the name in Python's repr.
func jiraSortClause(name string) (string, error) {
	clause, err := pkgclient.JiraSortClause(name)
	var unknown *pkgclient.UnknownSortError
	if errors.As(err, &unknown) {
		return "", fmt.Errorf("no sort %s. Available: %s", pyRepr(unknown.Name), strings.Join(unknown.Available, ", "))
	}
	return clause, err
}

// jiraProject is the project a command acts on: the flag, then the config, then
// the profile's built-in.
//
// The section is the issues role's own KIND rather than the literal "jira",
// which for a Jira role is the same lookup it always was. A GitLab
// organisation has no `project` setting at all -- its projects are the
// `repos` list all three of its roles share -- so the single configured one
// is the default, and with several configured this answers empty and lets the
// adapter refuse by name. Guessing which of several projects somebody meant
// is the same mistake as guessing which project a bare issue number belongs
// to.
// noProjectErr is the one wording for "this needs a project, and neither the
// configuration nor a flag supplied one". Three commands take jiraProject's
// value and cannot proceed without it; before #83 each built a request around
// the empty string instead -- a `project = ` clause, a createmeta path with a
// double slash, and a create payload with an empty key -- so the server
// answered about a malformed request rather than about the missing setting.
//
// It is not inside jiraProject because an empty answer is legitimate there:
// a GitLab role with several repos returns one deliberately and lets the
// adapter refuse by name, in the vocabulary that role actually uses.
// noProjectErr is noProjectErr for a command whose project is read from the
// resolution: with nothing resolved, "pass --project" is the wrong advice --
// there is no tracker to pass it to -- so the resolution's own failure is
// reported instead (E1).
func (e *Env) noProjectErr(what string) error {
	if e.Cfg.Resolution == nil {
		return resolutionFailure(e.Cfg)
	}
	return noProjectErr(what)
}

func noProjectErr(what string) error {
	return fmt.Errorf("%s needs a project: none is configured for the issues role, and --project was not passed.\n"+
		"  pass --project <KEY>, or set one in %s", what, config.Path())
}

func (e *Env) jiraProject(flag string) string {
	if flag != "" {
		return flag
	}
	s, err := e.source(config.RoleIssues)
	if err != nil {
		return ""
	}
	project := e.Cfg.Eff.String(s.Kind, "project")
	switch s.Kind {
	case "gitlab", "github":
		// An issue on GitHub or GitLab lives in a repository, so one rule
		// for both: the one configured repository is the project, and with
		// several there is none, and the adapter asks every one. GitHub
		// alone had no such default (P4-D's J), so a one-repository GitHub
		// organisation got no issue tab where a GitLab one did.
		//
		// github.project is the OWNER the code role lists the repositories
		// of -- the command antler tui's "Repos in the project" hands a
		// person who has none -- and read as the listing's repository it
		// refused every listing as not owner/repo, so an owner is no project
		// here. One naming a repository is still read, before the one
		// configured repository. gitlab.project, a group, is never one.
		if s.Kind == "github" && strings.Contains(project, "/") {
			return project
		}
		if repos := pkgclient.Projects(e.Cfg.Eff, s); len(repos) == 1 {
			return repos[0]
		}
		return ""
	}
	return project
}

// jiraProjects is every project a listing naming none covers (#162): the
// one jiraProject answers, when it answers one, and otherwise every key the
// organisation registers -- its own default and each of its projects entries.
//
// Only a Jira source contributes the second half. A GitLab or GitHub adapter
// already knows its repositories and searches them all when handed none, so
// naming them here too would be a second answer to "which repos".
func (e *Env) jiraProjects(flag string) []string {
	if p := e.jiraProject(flag); p != "" {
		return []string{p}
	}
	s, err := e.source(config.RoleIssues)
	if err != nil || s.Kind != "jira" || e.Cfg.Resolution == nil {
		return nil
	}
	return e.Cfg.Catalog.RegisteredStrings(e.Cfg.Resolution.Org, s.Kind, "project")
}

// searchIssues runs a listing against whatever fills the issues role, in the
// form that role can answer, and returns the line describing what was asked.
//
// This is where "JQL is Atlassian-specific" stops being a comment and becomes
// behaviour: a tracker that declares FeatureRawQuery gets the JQL, and one
// that does not gets the structured filters and never sees a clause it cannot
// parse. The adapter still refuses a Raw it cannot run -- that rail is not
// weakened -- but no command reaches it by accident any more.
func (e *Env) searchIssues(ctx context.Context, iq pkgclient.IssueQuery, limit int) (tracker.Issues, []tracker.Issue, int, string, error) {
	issues, _, err := e.issues(config.RoleIssues)
	if err != nil {
		return nil, nil, 0, "", err
	}
	q, shown, err := chooseIssueQuery(issues.Capabilities(), iq)
	if err != nil {
		return nil, nil, 0, "", err
	}
	iss, total, err := issues.Search(ctx, q, limit)
	if err != nil {
		// A GitHub or GitLab tracker with no repository has nowhere to
		// look: said with the command that adds one (I2), which pkg/ cannot
		// name.
		var none *tracker.NoDefaultProjectError
		if errors.As(err, &none) {
			if step := e.addRepoStep(config.RoleIssues); step != "" {
				err = fmt.Errorf("%w\n  add one with:  %s", err, step)
			}
		}
		return nil, nil, 0, "", err
	}
	return issues, iss, total, shown, nil
}

// chooseIssueQuery is pkg/client's choice of which form a tracker is sent,
// with its typed refusals rendered in the command line's words. Dashboard
// sections go through it too (see sectionIssueQuery), so they are sent exactly
// what the command they mirror sends.
func chooseIssueQuery(caps tracker.Capabilities, iq pkgclient.IssueQuery) (tracker.Query, string, error) {
	q, shown, err := pkgclient.ChooseIssueQuery(caps, iq)
	var login *pkgclient.LoginNotSupportedError
	switch {
	case errors.Is(err, pkgclient.ErrNoProject):
		return tracker.Query{}, "", noProjectErr("listing issues")
	case errors.As(err, &login):
		return tracker.Query{}, "", fmt.Errorf(
			"this tracker identifies accounts by id rather than by login, so --assignee %q cannot be matched.\n"+
				"  use --mine for your own issues, which every tracker answers in its own terms",
			login.Login)
	}
	return q, shown, err
}

// emitModelOrRaw is the --json / --json-raw split EVERY migrated Jira read
// makes, in one place: --json-raw hands back the adapter's own last response
// bytes when it kept any, --json emits the normalised model, and neither
// touches the text renderer below it.
//
// It is one function rather than six copies because the copies were the
// problem: three of them were still emitting an envelope no command had ever
// printed, and a block repeated verbatim six times is a block nobody reads
// the seventh time. The model is `any` -- the six callers pass an issue, a
// slice of issues, comments, field schemas, transitions and link types --
// since render.Emit's own parameter is `any` and a type parameter here would
// only restate that.
// The adapter parameter is `any` rather than tracker.Issues: the wiki role
// needs the identical split, and the only thing this function ever asks of it
// is LastRaw. Typing it to one abstraction would have meant a second copy for
// the next one -- which is the defect described above, arriving again.
func emitModelOrRaw(env *Env, adapter any, model any) (bool, error) {
	asJSON, jsonRaw := env.jsonMode()
	if jsonRaw {
		type lastRawer interface{ LastRaw() []byte }
		if lr, ok := adapter.(lastRawer); ok {
			_, err := render.EmitRaw(env.Stdout, lr.LastRaw(), true)
			return true, err
		}
		// A kind with no raw escape hatch falls through to the model rather
		// than failing outright -- --json-raw asks for the server's bytes if
		// they're available, not for a guarantee every kind must keep them.
	}
	return render.Emit(env.Stdout, model, asJSON)
}

// issueHeaderFields is the two fields a "which issue is this, and where is it
// now" header prints. Named once so the request and what reads it cannot
// drift apart, the same way notifWatchedIssueFields is.
const issueHeaderFields = "summary,status"

// issueHeader reads just enough of an issue to caption a listing with it.
// A source that can narrow its request (narrowIssueReader) is asked for the
// two fields; one that cannot answers with its full Issue, which costs a
// wider response and nothing else.
func issueHeader(ctx context.Context, issues tracker.Issues, key string) (*tracker.Issue, error) {
	if nr, ok := issues.(narrowIssueReader); ok {
		return nr.IssueWithFields(ctx, key, issueHeaderFields)
	}
	return issues.Issue(ctx, key, nil)
}

// ---------- shared list rendering ----------

func badgeLegend(p render.Painter, badges []state.Badge) string {
	// Printed only when it explains something on screen: NEW and UPD are two
	// letters of jargon on a line otherwise full of real content, and a legend
	// under a list where nothing is marked is pure noise.
	marked := false
	for _, b := range badges {
		if strings.TrimSpace(string(b)) != "" {
			marked = true
			break
		}
	}
	if !marked {
		return ""
	}
	return fmt.Sprintf("\n  %s never opened  ·  %s changed since you read it",
		p.Paint("NEW", "green"), p.Paint("UPD", "yellow"))
}

// matchLine is the count line above a listing.
//
// A negative total means the server did not say how many match -- GitLab
// omits X-Total past a threshold, which is gitlabv4.TotalUnknown and is
// measured, not assumed. The line then reports what arrived and claims
// nothing else: printing "-1 matching" would be nonsense, and substituting
// len(issues) would be a number that looks right and is wrong exactly when
// the answer matters most.
func matchLine(total, shown int) string {
	if total < 0 {
		return fmt.Sprintf("showing %d; the server did not say how many match", shown)
	}
	return fmt.Sprintf("%d matching; showing %d", total, shown)
}

func issueBadges(env *Env, issues []tracker.Issue) []state.Badge {
	rows := make([]state.Row, 0, len(issues))
	for _, i := range issues {
		rows = append(rows, state.Row{Key: env.issueRefKeyOrFallback(i.Key), Updated: i.Updated})
	}
	// Rail 15: a list badges from the marks and never advances them.
	return state.Badges(env.loadState(state.Path()), rows)
}

// printIssues is the shared listing used by jql, issues and mine. total is
// the server's own reported count, not len(issues) -- see
// tracker.Issues.Search's own doc comment for why those answer different
// questions once limit bounds a page.
//
// src is the tracker that answered, which a fan-out block's rows name.
func printIssues(env *Env, src config.Source, issues []tracker.Issue, total int, extra []jira.Resolved) {
	out, p := env.Stdout, env.painter()
	fmt.Fprintf(out, "\n%s\n\n", matchLine(total, len(issues)))
	badges := issueBadges(env, issues)
	for n, i := range issues {
		asg := person(displayName(i.Assignee))
		if asg == "" {
			asg = "unassigned"
		}
		fmt.Fprintf(out, "  %s%s[%-16s] %s\n",
			badges[n], env.issueKeyCell(src, i.Key), i.Status, render.Trunc(render.Line(i.Summary), 66))
		fmt.Fprintf(out, "  %s%-13s  %s · %s · %s\n",
			"    ", "", i.Type, asg, clip(i.Updated, 10))
		for _, e := range extra {
			text := render.Line(i.Extra[e.ID])
			fmt.Fprintf(out, "  %s%-13s  %s: %s\n", "    ", "", strings.ToLower(render.Line(e.Name)),
				emptyOr(render.Trunc(text, 66), text))
		}
	}
	if len(issues) > 0 {
		fmt.Fprintln(out, badgeLegend(p, badges))
		fmt.Fprintln(out, "  read one with:  antler issue <KEY>")
	}
}

// issueKeyCell is an issue row's key column, its trailing gap included:
// the key padded to 13 as it always was, or -- in a fan-out block -- the ref,
// which no width fits, followed by two spaces.
func (e *Env) issueKeyCell(src config.Source, key string) string {
	if !e.refRows {
		return fmt.Sprintf("%-13s ", key)
	}
	return e.rowKey(src, key) + "  "
}

func nameOf(v any, key string) string {
	m, _ := v.(map[string]any)
	s, _ := m[key].(string)
	return s
}

// ---------- comments ----------

func commentsRegistration() registration {
	return registration{
		spec: Spec{
			Name:  "comments",
			Args:  []Arg{{Name: "key"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: []Flag{{Long: "--limit", Short: "-n", Kind: Int, DefInt: 20, Help: "at most N comments"}},
		},
		help:  "fetch an issue's comments",
		group: "issue",
		// The name is unchanged by this move -- see attachmentGetRegistration
		// for why that still needs an explicit retired name, not a derived one.
		retired: []string{"comments"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "fetch an issue's comments", runComments)
		},
	}
}

func runComments(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	key := args[0]

	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	cs, total, err := issues.Comments(ctx, key, flags.Int("limit"))
	if err != nil {
		return err
	}

	// Same split runIssue makes: --json-raw wants the server's own envelope
	// (startAt/maxResults/total riding alongside the array), read back off
	// the adapter's LastRaw() rather than issuing the request a second time.
	// Plain --json now emits the model, like runIssue's -- Doc's own
	// MarshalJSON is what makes that safe: cs[i].Body no longer needs
	// decoding a second time to keep the comment's own text in the output.
	if handled, err := emitModelOrRaw(env, issues, cs); handled {
		return err
	}

	out, p := env.Stdout, env.painter()
	// A tracker that does not say how many comments exist reports -1, and
	// "2 of -1 comments" printed the sentinel at the user. The count in hand
	// is still worth stating; the total simply is not known.
	switch {
	case total < 0:
		fmt.Fprintf(out, "\n%s: %d comment(s)\n\n", key, len(cs))
	case total > len(cs):
		// The tracker keeps the newest (tracker.Issues.Comments), so the ones
		// a capped read left out are the older ones, which belong above the
		// oldest shown -- where this line is.
		fmt.Fprintf(out, "\n%s: %d of %d comments\n  (%d older ones not loaded; raise -n to read them)\n\n",
			key, len(cs), total, total-len(cs))
	default:
		fmt.Fprintf(out, "\n%s: %d of %d comments\n\n", key, len(cs), total)
	}
	for _, c := range cs {
		who := person(c.Author.DisplayName)
		fmt.Fprintln(out, p.Paint(fmt.Sprintf("--- %s  %s ---", who, clip(c.Created, 19)), "bold"))
		fmt.Fprintln(out, render.Trunc(c.Body.Text(), env.Opts.MaxChars))
		fmt.Fprintln(out)
	}
	return nil
}

// ---------- issue query ----------

// queryRegistration is `antler issue query`: the tracker's own query language,
// sent verbatim (#162). It was `antler jql`, and JQL was the only language it
// spoke; GitLab's GLQL and GitHub's search syntax are the same idea on the
// other two trackers, so the command is named for what it does to the
// tracker rather than for one vendor's language. `jql` stays as the retired
// flat name every installed skill still uses.
func queryRegistration() registration {
	return registration{
		spec: Spec{
			Name: "query",
			Args: []Arg{{Name: "query", Nargs: "?"}},
			Flags: []Flag{
				{Long: "--limit", Short: "-n", Kind: Int, DefInt: 20, Help: "at most N issues"},
				{Long: "--field", Kind: StringSlice,
					Help: "also fetch this field with every issue, by name or id; repeatable"},
			},
		},
		help:    "search issues in the tracker's own query language: JQL, GLQL or GitHub search",
		group:   "issue",
		retired: []string{"jql"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec,
				"search issues in the tracker's own query language: JQL, GLQL or GitHub search", runQuery)
		},
	}
}

// runQuery sends the query as typed. Nothing checks it first: every one of
// the three servers answers a malformed query with a sentence of its own, and
// a parser here would be a second, drifting answer to what the language is.
func runQuery(env *Env, spec Spec, flags flagLookup, args []string) error {
	query := ""
	if len(args) > 0 {
		query = args[0]
	}
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	caps := issues.Capabilities()
	if !caps.Can(tracker.FeatureRawQuery) {
		return fmt.Errorf("the issues role is %s, which has no query language.\n"+
			"  narrow with the structured filters instead:  antler issues --help,  antler mine --help",
			env.settingSection(config.RoleIssues))
	}
	if query == "" {
		// Only JQL has a default, because only Jira's is one this tool has
		// always had: a project's unfinished work.
		if !caps.Speaks(tracker.LanguageJQL) {
			return fmt.Errorf("name a query: this tracker's language is %s", caps.Language)
		}
		query = pkgclient.ProjectClause(env.jiraProjects("")) + " AND status != Done ORDER BY updated DESC"
	}
	// --field resolves as `issue --field` does, and the values ride in the
	// one search: a report over a custom field is otherwise one `issue` read
	// per row. On a tracker with no custom fields every name comes back
	// absent and nothing extra is asked for.
	extra, absent, err := env.resolveFieldNames(context.Background(), flags.Strings("field"))
	if err != nil {
		return err
	}
	ids := make([]string, len(extra))
	for i, e := range extra {
		ids[i] = e.ID
	}
	iss, total, err := issues.Search(context.Background(), tracker.Query{Raw: query, Fields: ids}, flags.Int("limit"))
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, iss); handled {
		return err
	}
	src, _ := env.issuesSource()
	printIssues(env, src, iss, total, extra)
	for _, name := range absent {
		// Absent is not empty: this instance has no such field at all.
		fmt.Fprintf(env.Stdout, "%s\n", env.painter().Paint(fmt.Sprintf("  (no field named %s here)", pyRepr(name)), "dim"))
	}
	return nil
}

// ---------- issues ----------

func issuesRegistration() registration {
	return registration{
		spec: Spec{
			Name:    "issues",
			FansOut: true,
			Reads:   []config.Role{config.RoleIssues},
			Flags: []Flag{
				{Long: "--project", Kind: String, Scopes: true, Help: "a Jira project key, a GitLab project path or a GitHub owner/repo (default: from config)"},
				{Long: "--sprint", Kind: Bool, Help: "only issues in the project's open sprint (Jira only)"},
				{Long: "--assignee", Kind: String, Scopes: true, Help: "only issues assigned to this login"},
				{Long: "--unassigned", Kind: Bool, Help: "only issues with no assignee"},
				{Long: "--sort", Kind: String, DefStr: "updated", Choices: jiraSortNames(),
					Help: "ordering; updated is newest first"},
				{Long: "--limit", Short: "-n", Kind: Int, DefInt: 50, Help: "at most N issues"},
			},
		},
		help: "issues in a project, by sprint or assignee",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "issues in a project, by sprint or assignee", runIssues)
		},
	}
}

// issuesJQL and issuesFilter render pkg/client's one typed conflict in the
// flags' words. The builders themselves are pkg/client's.
func issuesJQL(projects []string, sprint bool, assignee string, unassigned bool, sort string) (string, error) {
	jql, err := pkgclient.IssuesJQL(projects, sprint, assignee, unassigned, sort)
	return jql, renderIssuesErr(err)
}

func issuesFilter(projects []string, sprint bool, assignee string, unassigned bool, sort string) (pkgclient.IssueQuery, error) {
	iq, err := pkgclient.IssuesFilter(projects, sprint, assignee, unassigned, sort)
	return iq, renderIssuesErr(err)
}

func renderIssuesErr(err error) error {
	var unknown *pkgclient.UnknownSortError
	switch {
	case errors.Is(err, pkgclient.ErrAssigneeAndUnassigned):
		return fmt.Errorf("--assignee and --unassigned are mutually exclusive.")
	case errors.As(err, &unknown):
		return fmt.Errorf("no sort %s. Available: %s", pyRepr(unknown.Name), strings.Join(unknown.Available, ", "))
	}
	return err
}

func runIssues(env *Env, spec Spec, flags flagLookup, args []string) error {
	projects := env.jiraProjects(flags.String("project"))
	project := strings.Join(projects, ", ")
	sort := flags.String("sort")
	iq, err := issuesFilter(projects, flags.Bool("sprint"), flags.String("assignee"),
		flags.Bool("unassigned"), sort)
	if err != nil {
		return err
	}
	issues, iss, total, shown, err := env.searchIssues(context.Background(), iq, flags.Int("limit"))
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, iss); handled {
		return err
	}
	// A tracker with no project key of its own -- GitHub has none, and
	// jiraProject answers empty for it -- left this as "issue(s) in  by
	// updated", naming neither the scope nor which repository answered. The
	// repos ARE the scope there, so they are what the header names.
	var scope []string
	if project != "" {
		scope = append(scope, project)
	} else if src, err := env.source(config.RoleIssues); err == nil {
		if repos := pkgclient.Projects(env.Cfg.Eff, src); len(repos) > 0 {
			scope = append(scope, strings.Join(repos, ", "))
		}
	}
	if flags.Bool("sprint") {
		scope = append(scope, "current sprint")
	}
	if a := flags.String("assignee"); a != "" {
		scope = append(scope, "assigned to "+a)
	}
	if flags.Bool("unassigned") {
		scope = append(scope, "unassigned")
	}
	// " in <scope>" is omitted entirely rather than left dangling when there
	// is nothing to name.
	in := ""
	if j := strings.Join(scope, " · "); j != "" {
		in = " in " + j
	}
	fmt.Fprintf(env.Stdout, "\n%s%s by %s\n", issueCount(total), in, sort)
	fmt.Fprintf(env.Stdout, "  %s\n", shown)
	src, _ := env.issuesSource()
	printIssues(env, src, iss, total, nil)
	return nil
}

// issueCount is the "N issue(s)" phrase, or an honest hedge when the server
// did not count -- see matchLine, which solves the same problem for the row
// above the listing.
func issueCount(total int) string {
	if total < 0 {
		return "issue(s)"
	}
	return fmt.Sprintf("%d issue(s)", total)
}

// ---------- mine ----------

func mineRegistration() registration {
	return registration{
		spec: Spec{
			Name:      "mine",
			FansOut:   true,
			Reads:     []config.Role{config.RoleIssues},
			OwnIssues: true,
			Flags: []Flag{
				{Long: "--limit", Short: "-n", Kind: Int, DefInt: 30, Help: "at most N issues"},
				{Long: "--all", Kind: Bool, Help: "include Done/closed issues"},
				{Long: "--status", Kind: String, Help: "filter to one status, e.g. 'In Progress' (GitLab: opened/closed/all)"},
				{Long: "--project", Kind: String, Scopes: true, Help: "restrict to one Jira project key, GitLab project path or GitHub owner/repo"},
			},
		},
		help:    "issues assigned to me",
		aliases: []string{"assigned"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "issues assigned to me", runMine)
		},
	}
}

func runMine(env *Env, spec Spec, flags flagLookup, args []string) error {
	all := flags.Bool("all")
	iq := pkgclient.MineFilter(all, flags.String("status"), flags.String("project"))

	issues, iss, total, shown, err := env.searchIssues(context.Background(), iq, flags.Int("limit"))
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, iss); handled {
		return err
	}
	out, p := env.Stdout, env.painter()
	scope := "open"
	if all {
		scope = "all"
	}
	fmt.Fprintf(out, "\n%s assigned to me (%s); showing %d\n", issueCount(total), scope, len(iss))
	fmt.Fprintf(out, "  %s\n\n", shown)
	badges := issueBadges(env, iss)
	src, _ := env.issuesSource()
	for n, i := range iss {
		prio := i.Priority
		if prio == "" {
			prio = "-"
		}
		fmt.Fprintf(out, "  %s%s[%-16s] %s\n",
			badges[n], env.issueKeyCell(src, i.Key), i.Status, render.Trunc(render.Line(i.Summary), 64))
		fmt.Fprintf(out, "  %s%-13s  %s · %s · updated %s\n",
			"    ", "", i.Type, prio, clip(i.Updated, 10))
	}
	if len(iss) > 0 {
		fmt.Fprintln(out, badgeLegend(p, badges))
		fmt.Fprintln(out, "  read one with:  antler issue <KEY>")
	} else {
		hint := ""
		if !all {
			hint = "; try --all to include Done"
		}
		fmt.Fprintf(out, "  (nothing assigned%s)\n", hint)
	}
	return nil
}

// ---------- attachments ----------

func attachmentsRegistration() registration {
	return registration{
		spec:  Spec{Name: "attachments", Args: []Arg{{Name: "key"}}, Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}}},
		help:  "list a Jira issue's attachments, with their ids",
		group: "issue",
		// The name is unchanged by this move -- see attachmentGetRegistration
		// for why that still needs an explicit retired name, not a derived one.
		retired: []string{"attachments"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list a Jira issue's attachments, with their ids", runAttachments)
		},
	}
}

// runAttachments lists what is attached to an issue. It goes through the
// adapter, like its sibling attachment-get: both read the same endpoint, and
// two paths to one endpoint is how one of them stops getting a fix.
func runAttachments(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	key := args[0]
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	atts, err := issues.Attachments(ctx, key)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, atts); handled {
		return err
	}
	out := env.Stdout
	if len(atts) == 0 {
		fmt.Fprintf(out, "\n%s: no attachments\n", key)
		return nil
	}
	plural := "s"
	if len(atts) == 1 {
		plural = ""
	}
	fmt.Fprintf(out, "\n%s: %d attachment%s\n\n", key, len(atts), plural)
	fmt.Fprintf(out, "  %-10s %9s  %-11s %-24s %s\n", "id", "size", "created", "author", "filename")
	for _, at := range atts {
		id := at.ID
		if id == "" {
			id = "?"
		}
		name := at.Filename
		if name == "" {
			name = "?"
		}
		// Sliced, not truncated: Trunc appends a "+N chars" note wider than the
		// column it would be explaining.
		author := person(displayName(at.Author))
		fmt.Fprintf(out, "  %-10s %9s  %-11s %-24s %s\n",
			id, render.HumanSize(at.Size), clip(at.Created, 10), clip(author, 24), name)
	}
	fmt.Fprintf(out, "\n  fetch: antler issue attachment-get %s --all\n", key)
	fmt.Fprintf(out, "  into:  %s\n", render.Tilde(jira.AttachDir(key)))
	return nil
}
