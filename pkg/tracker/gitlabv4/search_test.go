package gitlabv4

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// Spec D4, and the finding this phase was measured to catch. GitLab omits
// X-Total entirely past a threshold -- gitlab-org/gitlab's issues returned
// none while its labels returned 5652 -- so an absent header must come back
// as unknown, never as zero.
func TestAnAbsentTotalIsUnknownRatherThanZero(t *testing.T) {
	for _, c := range []struct {
		name, header string
		want         int
	}{
		{"the server counted", "5652", 5652},
		{"the server counted none", "0", 0},
		{"the server stopped counting", "", TotalUnknown},
		{"the server sent something unreadable", "many", TotalUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
				if c.header != "" {
					w.Header().Set("X-Total", c.header)
				}
				_, _ = w.Write([]byte("[" + oneIssue + "]"))
			})
			_, total, err := a.Search(context.Background(), tracker.Query{}, 20)
			if err != nil {
				t.Fatal(err)
			}
			if total != c.want {
				t.Errorf("total is %d, want %d", total, c.want)
			}
		})
	}
}

// The unknown total must not be len(issues): that is a number that looks
// right and is wrong exactly when the answer matters most.
func TestAnUnknownTotalIsNotTheNumberThatArrived(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + oneIssue + "," + oneIssue + "]"))
	})
	issues, total, err := a.Search(context.Background(), tracker.Query{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total == len(issues) {
		t.Errorf("total is %d, the number that arrived -- an absent X-Total must not be answered with len()", total)
	}
	if total != TotalUnknown {
		t.Errorf("total is %d, want TotalUnknown", total)
	}
}

func TestTheStructuredFiltersReachTheRequest(t *testing.T) {
	for _, c := range []struct {
		name, want string
		q          tracker.Query
	}{
		{"assignee by login", "assignee_username=a.assignee", tracker.Query{Assignee: "a.assignee"}},
		{"unassigned is the id None, not an empty login", "assignee_id=None", tracker.Query{Unassigned: true}},
		{"a state", "state=closed", tracker.Query{Status: "closed"}},
		{"an ordering", "order_by=updated_at", tracker.Query{OrderBy: "updated"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, asked := body(t, []string{oneProject}, `[]`)
			if _, _, err := a.Search(context.Background(), c.q, 20); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains((*asked)[0], c.want) {
				t.Errorf("asked %q, want it to carry %q", (*asked)[0], c.want)
			}
			if !strings.Contains((*asked)[0], "per_page=20") {
				t.Errorf("asked %q, want the limit to reach the request", (*asked)[0])
			}
		})
	}
}

// A filter GitLab has no vocabulary for is refused by name, with the values
// it does have listed -- rather than sent and answered with a 400.
func TestAFilterGitLabCannotExpressIsRefusedByName(t *testing.T) {
	for _, c := range []struct {
		name string
		q    tracker.Query
		says string
	}{
		{"a Jira status", tracker.Query{Status: "In Review"}, "opened or closed"},
		{"an ordering it has not got", tracker.Query{OrderBy: "assignee"}, "Available:"},
		{"a sprint", tracker.Query{Sprint: true}, "iteration"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, asked := body(t, []string{oneProject}, `[]`)
			_, _, err := a.Search(context.Background(), c.q, 20)
			if err == nil {
				t.Fatal("want a refusal")
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("refusal %q does not say %q", err, c.says)
			}
			if len(*asked) != 0 {
				t.Errorf("the refusal made %d request(s)", len(*asked))
			}
		})
	}
}

// The measurement that CONTRADICTS the spec, and the reason this is the most
// important test in the package.
//
// D8 predicted that a project with issues disabled answers 403. The wiki does;
// issues do NOT -- the list endpoint returns 200, an empty array and
// X-Total: 0, which is indistinguishable from a project that simply has no
// issues. "No issues" is what a reader acts on, so the silent version is worse
// than the refusal, and this is the phase whose whole premise is not shipping
// a plausible wrong answer.
func TestADisabledIssueListIsARefusalRatherThanNoIssues(t *testing.T) {
	var asked []string
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath())
		if strings.HasSuffix(r.URL.EscapedPath(), "/issues") {
			w.Header().Set("X-Total", "0")
			_, _ = w.Write([]byte(`[]`))
			return
		}
		// The project's own settings, which is where the truth is.
		_, _ = w.Write([]byte(`{"id":77,"issues_access_level":"disabled","wiki_access_level":"disabled"}`))
	})
	_, _, err := a.Search(context.Background(), tracker.Query{}, 20)
	if err == nil {
		t.Fatal("an empty list from a project with issues disabled must refuse, not report none")
	}
	if !strings.Contains(err.Error(), "disabled") || !strings.Contains(err.Error(), oneProject) {
		t.Errorf("refusal %q does not say which project or why", err)
	}
	if len(asked) != 2 {
		t.Errorf("asked %v, want the list and then the project", asked)
	}
}

// The probe runs ONLY on an empty result. A project that really has issues
// must not pay a second request per search.
func TestTheDisabledProbeCostsNothingWhenThereAreIssues(t *testing.T) {
	a, asked := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Total", "1")
		_, _ = w.Write([]byte("[" + oneIssue + "]"))
	})
	if _, _, err := a.Search(context.Background(), tracker.Query{}, 20); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Errorf("made %d requests for a non-empty search: %v", len(*asked), *asked)
	}
}

// An empty list from a project with issues ENABLED is still an empty list.
// The probe must not turn "nothing matched your filter" into a refusal.
func TestAnEmptyListFromAnEnabledProjectIsStillEmpty(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/issues") {
			w.Header().Set("X-Total", "0")
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"id":77,"issues_access_level":"enabled"}`))
	})
	list, total, err := a.Search(context.Background(), tracker.Query{}, 20)
	if err != nil {
		t.Fatalf("an enabled project with no matches is not an error: %v", err)
	}
	if len(list) != 0 || total != 0 {
		t.Errorf("got %d issues total=%d", len(list), total)
	}
}

// A probe that fails must not turn a working read into an error: the question
// could not be answered, so the caller reports what it had.
func TestAFailedProbeLeavesTheAnswerAlone(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/issues") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	list, _, err := a.Search(context.Background(), tracker.Query{}, 20)
	if err != nil {
		t.Errorf("the probe failed and took the read with it: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("got %d issues", len(list))
	}
}

// The other half of the same measurement: one issue on a disabled project
// answers 404, which reads as "no such issue" and sends the reader looking for
// a typo that is not there.
func TestA404OnADisabledProjectSaysWhyRatherThanNotFound(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.EscapedPath(), "/issues/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404 Not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":77,"issues_access_level":"disabled"}`))
	})
	_, err := a.Issue(context.Background(), "acme/widgets#1", nil)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("got %v, want the disabled explanation", err)
	}
}

// ...and a 404 on an ENABLED project stays a 404. Explaining every missing
// issue as a disabled feature would be the opposite mistake.
func TestA404OnAnEnabledProjectStaysNotFound(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.EscapedPath(), "/issues/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"id":77,"issues_access_level":"enabled"}`))
	})
	_, err := a.Issue(context.Background(), "acme/widgets#999", nil)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "disabled") {
		t.Errorf("a missing issue was explained as a disabled feature: %v", err)
	}
}
