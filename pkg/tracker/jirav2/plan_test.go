package jirav2

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

type planSender struct {
	sent  []string
	reply string
}

func (s *planSender) Send(_ context.Context, method, path string, _ url.Values, body any) ([]byte, bool, error) {
	b, _ := json.Marshal(body)
	s.sent = append(s.sent, method+" "+path+" "+string(b))
	return []byte(s.reply), true, nil
}

func TestPlanningSendsOneRequestPerMove(t *testing.T) {
	s := &planSender{}
	a, ctx := NewWriter(nil, "", s), context.Background()
	for _, err := range []error{
		a.Rank(ctx, []string{"SYN-1", "SYN-2"}, "SYN-9", ""),
		a.Rank(ctx, []string{"SYN-1"}, "", "SYN-9"),
		a.MoveToSprint(ctx, 101, []string{"SYN-1"}),
		a.MoveToBacklog(ctx, []string{"SYN-1"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := `PUT /rest/agile/1.0/issue/rank {"issues":["SYN-1","SYN-2"],"rankBeforeIssue":"SYN-9"}
PUT /rest/agile/1.0/issue/rank {"issues":["SYN-1"],"rankAfterIssue":"SYN-9"}
POST /rest/agile/1.0/sprint/101/issue {"issues":["SYN-1"]}
POST /rest/agile/1.0/backlog/issue {"issues":["SYN-1"]}`
	if got := strings.Join(s.sent, "\n"); got != want {
		t.Errorf("sent\n%s\nwant\n%s", got, want)
	}
}

func TestARankTheServerRefusedInPartIsAnError(t *testing.T) {
	s := &planSender{reply: `{"entries":[{"issueKey":"SYN-1","status":200},{"issueKey":"SYN-2","status":403,"errors":["No permission"]}]}`}
	a := NewWriter(nil, "", s)
	err := a.Rank(context.Background(), []string{"SYN-1", "SYN-2"}, "SYN-9", "")
	if err == nil || !strings.Contains(err.Error(), "SYN-2: No permission") {
		t.Errorf("error is %v", err)
	}
	if err := a.Rank(context.Background(), []string{"SYN-1"}, "", ""); err == nil {
		t.Error("a rank with no place to go was sent")
	}
}

func TestTheBacklogIsTheBoardsOwnList(t *testing.T) {
	a, asked := requestHarness(t, `{"total":3,"issues":[{"key":"SYN-1","fields":{"summary":"One","status":{"id":"4","name":"Open"}}}]}`)
	cards, total, err := a.Backlog(context.Background(), tracker.BoardIssueQuery{Board: 2}, 50)
	if err != nil || total != 3 || len(cards) != 1 || cards[0].StatusID != "4" {
		t.Fatalf("cards %+v, total %d, error %v", cards, total, err)
	}
	if got := (*asked)[0].Path; got != "/rest/agile/1.0/board/2/backlog" {
		t.Errorf("asked %s", got)
	}
	if _, err := a.OpenSprints(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[1].Query().Get("state"); got != "active,future" {
		t.Errorf("sprints asked for state %q", got)
	}
}

func TestAnAssigneeIsSearchedTheWayEachDeploymentTakes(t *testing.T) {
	for deployment, want := range map[string]struct{ param, id string }{"": {"username", "pat.sample"}, DeploymentCloud: {"query", "acc-1"}} {
		a, asked := requestHarness(t, `[{"name":"pat.sample","accountId":"acc-1","displayName":"Pat Sample"}]`)
		a.deployment = deployment
		got, err := a.Assignable(context.Background(), "SYN-1", "pat", 20)
		if err != nil || len(got) != 1 || got[0].ID != want.id {
			t.Fatalf("%q: %+v, %v", deployment, got, err)
		}
		if q := (*asked)[0].Query(); q.Get(want.param) != "pat" || q.Get("issueKey") != "SYN-1" {
			t.Errorf("%q asked %v", deployment, q)
		}
	}
}

// Cloud's documented keys differ from Data Center's; no Cloud site has
// answered this yet.
func TestWhatAnIssueNeedsIsReadFromEitherDeployment(t *testing.T) {
	for _, key := range []string{"values", "issueTypes"} {
		a, _ := requestHarness(t, `{"`+key+`":[{"id":"1","name":"Bug"}]}`)
		if got, err := a.IssueTypes(context.Background(), "SYN"); err != nil || len(got) != 1 || got[0].Name != "Bug" {
			t.Errorf("%s: %+v, %v", key, got, err)
		}
	}
	for _, key := range []string{"values", "fields"} {
		a, _ := requestHarness(t, `{"`+key+`":[{"fieldId":"summary","name":"Summary","required":true}]}`)
		got, err := a.CreateMeta(context.Background(), "SYN", "1")
		if err != nil || len(got) != 1 || got[0].ID != "summary" || !strings.Contains(string(a.LastRaw()), "summary") {
			t.Errorf("%s: %+v, %v", key, got, err)
		}
	}
}
