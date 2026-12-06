// Query building: the filters a listing narrows by, rendered in both forms a
// tracker can be asked (JQL for the ones that speak it, the neutral structured
// query for the rest), and the Confluence and board query helpers that share
// their rules.
//
// Every refusal here is typed and names no command or flag. The command line
// renders them back into the sentences people have always seen; a program
// built on pkg/client gets the facts and words of its own.
package client

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// JiraSorts are the orderings an issue list can take, in the order the TUI
// cycles them. Direction is baked in rather than being a second axis: each is
// the one anybody wants, and "oldest updated first" is not a view.
var JiraSorts = []struct{ Name, Clause string }{
	{"updated", "updated DESC"},
	{"priority", "priority DESC"},
	{"key", "key ASC"},
	{"summary", "summary ASC"},
	{"assignee", "assignee ASC"},
	{"status", "status ASC"},
}

// JiraSortNames is JiraSorts' names, in order.
func JiraSortNames() []string {
	out := make([]string, len(JiraSorts))
	for i, s := range JiraSorts {
		out[i] = s.Name
	}
	return out
}

// UnknownSortError is a sort name JiraSorts does not have.
type UnknownSortError struct {
	Name      string
	Available []string
}

func (e *UnknownSortError) Error() string {
	return fmt.Sprintf("no sort %q. Available: %s", e.Name, strings.Join(e.Available, ", "))
}

// JiraSortClause is the ORDER BY clause for a sort name.
func JiraSortClause(name string) (string, error) {
	for _, s := range JiraSorts {
		if s.Name == name {
			return s.Clause, nil
		}
	}
	return "", &UnknownSortError{Name: name, Available: JiraSortNames()}
}

// ErrAssigneeAndUnassigned is a filter that asks for an assignee and for none.
var ErrAssigneeAndUnassigned = errors.New("assignee and unassigned are mutually exclusive")

// ErrNoProject is a JQL listing that needs a project and was given none.
var ErrNoProject = errors.New("no project to list issues in")

// LoginNotSupportedError is an assignee login put to a tracker that
// identifies accounts by id.
type LoginNotSupportedError struct{ Login string }

func (e *LoginNotSupportedError) Error() string {
	return fmt.Sprintf("this tracker identifies accounts by id rather than by login, so %q cannot be matched", e.Login)
}

// IssueQuery is one listing's filter in BOTH forms: the neutral one every
// tracker can answer, and the JQL rendering of the same thing for the ones
// that speak it.
//
// Two forms rather than one, because neither reduces to the other. JQL is
// Atlassian-specific and cannot be produced for a tracker that has no query
// language; and a structured query cannot express an arbitrary JQL string a
// person typed. Each command builds both from the same flags, which is what
// keeps them describing the same filter -- deriving one from the other would
// mean a JQL parser or a JQL generator, and both are a second implementation
// of the filter.
type IssueQuery struct {
	Query tracker.Query
	JQL   string
	// ProjectMissing marks a listing whose JQL interpolates the project
	// unconditionally and was given none, so it builds a clause no server
	// can parse. mine is never one: MineJQL adds the clause only when there
	// is a project.
	ProjectMissing bool
}

// SprintClause is "in the project's open sprint", in JQL. Named because two
// builders spell it -- IssuesJQL, and the command line's dashboard sections
// asking for their own issues in the sprint -- and two literals are two
// answers.
//
// openSprints() rather than reading the Sprint field: that field lists every
// sprint an issue has ever been in, so it names closed ones too.
const SprintClause = "sprint in openSprints()"

// IssuesJQL builds the query from the filters that narrow it.
//
// assignee and unassigned are separate because "nobody" is not a login: folding
// it into assignee would need a sentinel string some real user could one day be
// called. There is no status filter -- these lists are about what the project
// has been doing, so Done issues belong in them, unlike mine, which is a
// worklist.
func IssuesJQL(projects []string, sprint bool, assignee string, unassigned bool, sort string) (string, error) {
	if assignee != "" && unassigned {
		return "", ErrAssigneeAndUnassigned
	}
	clauses := []string{ProjectClause(projects)}
	if sprint {
		clauses = append(clauses, SprintClause)
	}
	if assignee != "" {
		clauses = append(clauses, `assignee = "`+strings.ReplaceAll(assignee, `"`, "")+`"`)
	} else if unassigned {
		clauses = append(clauses, "assignee IS EMPTY")
	}
	clause, err := JiraSortClause(sort)
	if err != nil {
		return "", err
	}
	return strings.Join(clauses, " AND ") + " ORDER BY " + clause, nil
}

// ProjectClause is "these projects", in JQL: one is `project = K`, several
// are `project in (A, B)` (#162). None is left as `project = `, which
// ChooseIssueQuery refuses before it is sent.
func ProjectClause(projects []string) string {
	if len(projects) > 1 {
		return "project in (" + strings.Join(projects, ", ") + ")"
	}
	if len(projects) == 1 {
		return "project = " + projects[0]
	}
	return "project = "
}

// IssuesFilter is IssuesJQL's neutral twin: the same flags, as the structured
// query a tracker without JQL answers. Both are built from one call so the two
// forms cannot describe different filters.
//
// The structured form names a project only when there is exactly one: with
// none (or several, which only a Jira source hands in) a GitLab or GitHub
// adapter searches every repository it is configured for.
func IssuesFilter(projects []string, sprint bool, assignee string, unassigned bool, sort string) (IssueQuery, error) {
	jql, err := IssuesJQL(projects, sprint, assignee, unassigned, sort)
	if err != nil {
		return IssueQuery{}, err
	}
	project := ""
	if len(projects) == 1 {
		project = projects[0]
	}
	// No Status: like IssuesJQL, this is a listing of what the project has
	// been doing rather than a worklist, so finished issues belong in it.
	return IssueQuery{
		JQL:            jql,
		ProjectMissing: len(projects) == 0,
		Query: tracker.Query{
			Project: project, Sprint: sprint,
			Assignee: assignee, Unassigned: unassigned, OrderBy: sort,
		},
	}, nil
}

// MineJQL is the worklist query: what is assigned to me and not finished.
//
// Factored out so the TUI's My issues screen runs the same one. It is a
// worklist rather than a listing, which is why -- unlike IssuesJQL -- it
// filters out Done by default.
func MineJQL(all bool, status, project string) string {
	clauses := []string{"assignee = currentUser()"}
	if !all {
		clauses = append(clauses, "statusCategory != Done")
	}
	if status != "" {
		clauses = append(clauses, `status = "`+strings.ReplaceAll(status, `"`, "")+`"`)
	}
	if project != "" {
		clauses = append(clauses, "project = "+project)
	}
	return strings.Join(clauses, " AND ") + " ORDER BY updated DESC"
}

// MineFilter is MineJQL's neutral twin, built from the same flags for the
// reason IssuesFilter is.
//
// "open" is the neutral spelling of the status this worklist defaults to, not
// GitLab's own word for it -- MineJQL says the same thing as
// `statusCategory != Done`, and each adapter maps the word to its server's
// vocabulary or refuses it by name. An explicit status wins over it: a
// person who named a status meant that status.
func MineFilter(all bool, status, project string) IssueQuery {
	q := tracker.Query{Mine: true, Project: project, Status: status, OrderBy: "updated"}
	if status == "" && !all {
		q.Status = "open"
	}
	return IssueQuery{JQL: MineJQL(all, status, project), Query: q}
}

// ChooseIssueQuery is which of a listing's two forms a tracker is sent, and
// the line describing it -- the half of a search that asks nothing of the
// network, split out so a dashboard section is sent exactly what the command
// it mirrors sends rather than a second answer to "which form does this
// tracker read".
func ChooseIssueQuery(caps tracker.Capabilities, iq IssueQuery) (tracker.Query, string, error) {
	// A login in an assignee clause is refused BY NAME when the tracker says
	// it has no logins, rather than being sent and coming back as a 400
	// naming a field the user never typed.
	//
	// The check has to be here and not in the adapter: by the time the query
	// reaches Search it is a raw JQL string, and a login inside it is
	// indistinguishable from any other clause. This is the last place the
	// login is still a value rather than text.
	//
	// Jira Cloud is why it exists -- it has no usernames on any API version,
	// so `assignee = "p.sample"` cannot match anybody there.
	if iq.Query.Assignee != "" && !caps.Can(tracker.FeatureAssigneeByLogin) {
		return tracker.Query{}, "", &LoginNotSupportedError{Login: iq.Query.Assignee}
	}
	if caps.Speaks(tracker.LanguageJQL) {
		// IssuesJQL interpolates the project into a `project = ` clause, so
		// an empty one is sent as `project = ` and comes back as a syntax
		// error naming neither the project nor the configuration that failed
		// to supply it. The refusal has to be here rather than in IssuesJQL:
		// IssuesFilter builds BOTH forms for every tracker, and a tracker
		// without a query language answers the structured one, where an
		// absent project is a filter nobody set rather than a broken clause.
		if iq.ProjectMissing {
			return tracker.Query{}, "", ErrNoProject
		}
		return tracker.Query{Raw: iq.JQL}, "jql: " + iq.JQL, nil
	}
	return iq.Query, DescribeQuery(iq.Query), nil
}

// DescribeQuery renders the structured filter the way the JQL line renders
// the other one: so a person can see what was actually asked for.
//
// It is not a query language and does not try to look like one. A listing
// that printed nothing here would leave "why is this issue missing" with no
// answer at all, which is the question the jql line has always existed to
// settle.
func DescribeQuery(q tracker.Query) string {
	var parts []string
	if q.Project != "" {
		parts = append(parts, "project="+q.Project)
	}
	switch {
	case q.Mine:
		parts = append(parts, "assignee=me")
	case q.Unassigned:
		parts = append(parts, "assignee=none")
	case q.Assignee != "":
		parts = append(parts, "assignee="+q.Assignee)
	}
	if q.Status != "" {
		parts = append(parts, "state="+q.Status)
	}
	if q.Sprint {
		parts = append(parts, "sprint=open")
	}
	if q.OrderBy != "" {
		parts = append(parts, "sort="+q.OrderBy)
	}
	if len(parts) == 0 {
		return "filter: everything"
	}
	return "filter: " + strings.Join(parts, "  ")
}

var jqlOrderBy = regexp.MustCompile(`(?i)\s+order\s+by\s`)

// JQLAnd joins JQL clauses with AND, each in parentheses when there are
// several (an OR inside one must not leak into the next). An empty part is
// dropped. An ORDER BY is not a clause and cannot sit inside parentheses, so
// only the LAST part's is kept, after the join: the board's own ordering is
// not the one the caller asked for.
func JQLAnd(parts ...string) string {
	var bodies []string
	order := ""
	for i, p := range parts {
		body, tail := strings.TrimSpace(p), ""
		if loc := jqlOrderBy.FindStringIndex(" " + body + " "); loc != nil {
			padded := " " + body + " "
			body = strings.TrimSpace(padded[:loc[0]])
			tail = strings.TrimSpace(padded[loc[0]:])
		} else if strings.HasPrefix(strings.ToLower(body), "order by ") {
			body, tail = "", body
		}
		if i == len(parts)-1 {
			order = tail
		}
		if body != "" {
			bodies = append(bodies, body)
		}
	}
	var joined string
	switch len(bodies) {
	case 0:
	case 1:
		joined = bodies[0]
	default:
		wrapped := make([]string, len(bodies))
		for i, b := range bodies {
			wrapped[i] = "(" + b + ")"
		}
		joined = strings.Join(wrapped, " AND ")
	}
	if order != "" {
		if joined == "" {
			return order
		}
		return joined + " " + order
	}
	return joined
}

// cqlOperator recognises a query that is already CQL rather than bare words.
var cqlOperator = regexp.MustCompile(`[~=<>]|\bAND\b|\bOR\b`)

// CQLQuery turns what a person typed into a Confluence query: bare words
// become a text search, and something already CQL is left alone.
//
// Factored out of the command so the TUI's search runs the same rule. A second copy
// would let the two disagree about what a typed word means, which is a search
// that quietly matches something else.
func CQLQuery(q string) string {
	if cqlOperator.MatchString(q) {
		return q
	}
	return `text ~ "` + strings.ReplaceAll(q, `"`, "") + `"`
}
