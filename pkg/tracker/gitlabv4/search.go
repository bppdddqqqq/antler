package gitlabv4

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// TotalUnknown is what Search reports when the server did not say how many
// issues match.
//
// GitLab omits X-Total entirely past a threshold -- measured: gitlab-org/
// gitlab's issues returned no X-Total at all while its own labels endpoint
// returned 5652 and a small issue's notes returned 7. Every other paged GitLab
// endpoint in this toolchain has returned one, so this is the finding that
// would most plausibly have been implemented wrong.
//
// It is -1 rather than 0 because 0 is a real answer: reading an absent header
// as zero prints "0 matching; showing 20", which is worse than the
// understatement the second return value exists to prevent. It is -1 rather
// than a pointer or a third return value because every caller already handles
// an int, and the alternative -- reporting len(issues) -- is a number that
// looks right and is wrong exactly when the answer matters most (spec D4).
const TotalUnknown = -1

// searchOrder maps tracker.Query.OrderBy onto GitLab's own order_by.
//
// The keys are the USER-FACING sort names, which is what OrderBy is documented
// to carry -- forge.PRFilter's idiom, each adapter mapping the same vocabulary
// onto its own. GitLab's is a small closed set rather than Jira's "any field,
// any direction", so a name it has not got is refused by name rather than
// sent: GitLab answers an unknown order_by with a 400 naming its own accepted
// values, which is a worse sentence than this one and arrives a request later.
//
// One caveat measured rather than read, because it looks like a bug here and
// is not: `order_by=priority` is documented and accepted, and gitlab.com
// answers 500 for it on a very large project (gitlab-org/gitlab) while
// answering it fine on a small one. It is a server-side failure at scale, not
// a wrong parameter, so it is NOT mapped away or refused -- refusing a sort
// that works on most projects because one enormous project cannot do it would
// be this adapter overruling the server.
//
// "summary" and "title" are the same sort under the two vocabularies' own
// words -- tracker.Issue calls the field Summary and GitLab calls it title --
// so both map rather than one of them being refused over a synonym. The CLI's
// other three sort names (key, assignee, status) have no GitLab counterpart
// and are refused: an iid is not a sortable key, and GitLab orders by neither
// of the other two.
var searchOrder = map[string]string{
	"updated":  "updated_at",
	"created":  "created_at",
	"priority": "priority",
	"summary":  "title",
	"title":    "title",
	"due":      "due_date",
}

func searchOrderNames() []string {
	out := make([]string, 0, len(searchOrder))
	for k := range searchOrder {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DefaultProject is what a search naming no project searches, when it is
// one project: the one configured, or a refusal by name when there is none.
// Several configured is not a refusal any more (#162) -- Search then asks
// each of them -- so the answer is the first, and antler tui, which asks this at
// load through tracker.ProjectDefaulter, only needs to know it is not an
// error.
func (a *Adapter) DefaultProject() (string, error) {
	if len(a.projects) == 0 {
		return "", &tracker.NoDefaultProjectError{Msg: fmt.Sprintf("a GitLab issue search names one project, and source %q has none configured",
			a.source)}
	}
	return a.projects[0], nil
}

var _ tracker.ProjectDefaulter = (*Adapter)(nil)

// Search lists issues, narrowed by tracker.Query.
//
// Query.Raw is GLQL and goes to its own endpoint, verbatim (see glql.go).
// Otherwise it is the STRUCTURED half, against one project's REST listing:
// the one named, or with none named, every configured project, merged
// (tracker.SearchEach) -- a GitLab project is where its issues live, so "the
// organisation's issues" is one request per repo.
//
// limit reaches the request as per_page rather than slicing the response
// afterwards, for the reason tracker.Issues.Search's doc comment gives.
func (a *Adapter) Search(ctx context.Context, q tracker.Query, limit int) ([]tracker.Issue, int, error) {
	if q.Raw != "" {
		return a.searchGLQL(ctx, q.Raw, limit)
	}
	if q.Sprint {
		// GitLab's iterations are a premium feature with their own vocabulary
		// and no model here, and a sprint filter that quietly matched
		// everything would be a filter returning the wrong set.
		return nil, 0, fmt.Errorf("this tracker has no sprint: GitLab calls the nearest thing an iteration, and it is not modelled")
	}
	project := q.Project
	if project == "" && len(a.projects) > 1 {
		if q.Mine {
			// Asked once before the fan-out: Me is memoised, and a first
			// call from several goroutines at once would race to fill it.
			if _, err := a.Me(ctx); err != nil {
				return nil, 0, err
			}
		}
		raws := make([][]byte, len(a.projects))
		index := map[string]int{}
		for i, p := range a.projects {
			index[p] = i
		}
		out, total, err := tracker.SearchEach(ctx, a.projects, q.OrderBy, limit,
			func(ctx context.Context, p string) ([]tracker.Issue, int, error) {
				iss, total, raw, err := a.searchProject(ctx, q, p, limit)
				raws[index[p]] = raw
				return iss, total, err
			})
		a.lastRaw = tracker.JoinRaw(raws)
		return out, total, err
	}
	if project == "" {
		p, err := a.DefaultProject()
		if err != nil {
			return nil, 0, err
		}
		project = p
	}
	iss, total, raw, err := a.searchProject(ctx, q, project, limit)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	return iss, total, nil
}

// searchProject is one project's REST listing, narrowed by the structured
// fields of q. It returns the page's bytes rather than setting lastRaw,
// because SearchEach calls it concurrently.
func (a *Adapter) searchProject(ctx context.Context, q tracker.Query, project string, limit int) ([]tracker.Issue, int, []byte, error) {
	query := url.Values{}
	switch {
	case q.Unassigned:
		// GitLab spells it as the id 'None', not as an empty username: an
		// empty assignee_username matches everything, which is the silent
		// wrong-set failure again.
		query.Set("assignee_id", "None")
	case q.Mine:
		// "Whoever this credential is" is answered here rather than by the
		// caller resolving a login first, which is what tracker.Query.Mine's
		// own comment says and why it is a field. Me() is memoised, so a
		// process asking twice asks the server once.
		//
		// assignee_username rather than scope=assigned_to_me: scope is a
		// filter on the GLOBAL issues endpoint, and this one is per project,
		// where GitLab ignores it -- an ignored filter returns every issue in
		// the project as though they were all yours, which is the silent
		// wrong set this adapter refuses everywhere else.
		me, err := a.Me(ctx)
		if err != nil {
			return nil, 0, nil, err
		}
		query.Set("assignee_username", me.ID)
	case q.Assignee != "":
		query.Set("assignee_username", q.Assignee)
	}
	if q.Status != "" {
		state, err := stateFilter(q.Status)
		if err != nil {
			return nil, 0, nil, err
		}
		query.Set("state", state)
	}
	if q.OrderBy != "" {
		field, ok := searchOrder[q.OrderBy]
		if !ok {
			return nil, 0, nil, fmt.Errorf("GitLab cannot order issues by %q. Available: %s",
				q.OrderBy, strings.Join(searchOrderNames(), ", "))
		}
		query.Set("order_by", field)
		query.Set("sort", "desc")
	}
	if limit > 0 {
		query.Set("per_page", strconv.Itoa(limit))
	}

	var list []wireIssue
	raw, hdr, err := a.c.JSONRaw(ctx, base(project)+"/issues", query, &list)
	if err != nil {
		return nil, 0, nil, a.explainRefusal(ctx, err, project)
	}
	if len(list) == 0 {
		// The one case worth a second request. A project with issues
		// DISABLED answers this endpoint with 200 and an empty array --
		// measured, and contrary to the spec's D8, which predicted a 403 (see
		// accessLevel). "No issues" and "issues are switched off" then look
		// identical, and the first is what a reader would act on. The probe
		// runs only when the answer was empty, so a project that really has
		// issues never pays for it.
		if a.accessLevel(ctx, project, "issues_access_level") == "disabled" {
			return nil, 0, nil, DisabledRefusal(project, "issues")
		}
	}
	out := make([]tracker.Issue, len(list))
	for i := range list {
		out[i] = *list[i].toIssue(project)
	}
	return out, totalOf(hdr), raw, nil
}

// stateFilter maps a status word onto GitLab's two states. A third word is
// refused by name and told which two exist, rather than being sent and
// answered with a 400 about state.
func stateFilter(status string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "opened", "open":
		return "opened", nil
	case "closed":
		return "closed", nil
	case "all":
		return "all", nil
	}
	return "", fmt.Errorf("GitLab issues are opened or closed, so %q is not a state it can filter on", status)
}

// totalOf reads X-Total, and reports TotalUnknown when it is absent.
//
// See TotalUnknown for the measurement. An unparseable header is treated the
// same as an absent one: a total that cannot be read is not a total.
func totalOf(hdr web.Header) int {
	if hdr == nil {
		return TotalUnknown
	}
	raw := strings.TrimSpace(hdr.Get("X-Total"))
	if raw == "" {
		return TotalUnknown
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return TotalUnknown
	}
	return n
}
