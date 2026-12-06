package gitlabv4

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// mr is one merge request in a given GitLab state, updated at a given hour.
func mr(iid int, state string, hour int) string {
	return fmt.Sprintf(`{"id": 900000000, "iid": %d, "state": %q, "draft": false,
	 "title": "t", "description": "", "updated_at": "2026-09-11T%02d:00:00.000Z",
	 "source_branch": "s", "target_branch": "m", "web_url": "https://code.example.invalid/x",
	 "author": {"username": "a", "name": "A", "state": "active"}, "reviewers": []}`, iid, state, hour)
}

// `closed` is the pseudo-state for merged PLUS declined. GitLab keeps merged
// apart from closed, so it used to send state=closed alone -- the very request
// `declined` sends -- and drop every merged merge request (#143). It is two
// fetches now, merged newest-first and capped again, as on Bitbucket.
func TestClosedIsMergedPlusDeclined(t *testing.T) {
	var states []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := r.URL.Query().Get("state")
		states = append(states, st)
		w.Header().Set("Content-Type", "application/json")
		switch st {
		case "merged":
			_, _ = w.Write([]byte("[" + mr(1, "merged", 9) + "," + mr(2, "merged", 7) + "]"))
		case "closed":
			_, _ = w.Write([]byte("[" + mr(3, "closed", 8) + "," + mr(4, "closed", 6) + "]"))
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	a := New(c, "code.example.invalid", "test-code")

	got, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: "closed", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(states) != "[merged closed]" {
		t.Errorf("asked for states %v, want [merged closed]", states)
	}
	var rows []string
	for _, pr := range got {
		rows = append(rows, fmt.Sprintf("%d:%s", pr.ID, pr.State))
	}
	// Newest first across both fetches, then capped at the limit: iid 4 is
	// the oldest and falls off.
	if want := "[1:merged 3:declined 2:merged]"; fmt.Sprint(rows) != want {
		t.Errorf("rows = %v, want %s", rows, want)
	}
}

// Every name in the state table reaches a deliberate GitLab state, and the
// draft names all fetch the opened set.
func TestEveryStateNameSendsItsGitLabState(t *testing.T) {
	for _, c := range []struct{ state, wire string }{
		{"", "opened"},
		{"open", "opened"},
		{"draft", "opened"},
		{"draft+open", "opened"},
		{"open+draft", "opened"},
		{"all-open", "opened"},
		{"merged", "merged"},
		{"declined", "closed"},
		{"all", "all"},
	} {
		t.Run(c.state, func(t *testing.T) {
			a, asked := requestHarness(t, "[]")
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: c.state}); err != nil {
				t.Fatal(err)
			}
			if len(*asked) != 1 {
				t.Fatalf("got %d requests, want 1", len(*asked))
			}
			if got := (*asked)[0].Query().Get("state"); got != c.wire {
				t.Errorf("state = %q, want %q", got, c.wire)
			}
		})
	}
}

// Every listing asks for the most recently updated first (#177). GitLab's
// default was measured to be created_at, so under a small -n an old MR merged
// today fell outside the window -- and `closed` merged two such windows by
// updated_at, sorting sets chosen by another clock. Both of `closed`'s fetches
// are checked, since each has its own window.
func TestEveryListingAsksForTheMostRecentlyUpdatedFirst(t *testing.T) {
	for _, state := range []string{"", "open", "draft", "merged", "declined", "closed", "all"} {
		t.Run(state, func(t *testing.T) {
			a, asked := requestHarness(t, "[]")
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"),
				forge.PRFilter{State: state, Limit: 3}); err != nil {
				t.Fatal(err)
			}
			if len(*asked) == 0 {
				t.Fatal("no request was sent")
			}
			for _, u := range *asked {
				q := u.Query()
				if q.Get("order_by") != "updated_at" || q.Get("sort") != "desc" {
					t.Errorf("state=%s sent order_by=%q sort=%q, want updated_at desc",
						q.Get("state"), q.Get("order_by"), q.Get("sort"))
				}
			}
		})
	}
}

// A name outside the state table is refused by name, before any request. The
// `default:` used to read it as open, so a dashboard section written with
// "state": "merge" would have listed open merge requests under its title.
func TestAnUnknownStateIsRefusedBeforeAnyRequest(t *testing.T) {
	a, asked := requestHarness(t, "[]")
	_, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"), forge.PRFilter{State: "merge"})
	if err == nil || !strings.Contains(err.Error(), `unknown state "merge"`) {
		t.Fatalf("err = %v, want an unknown-state refusal naming %q", err, "merge")
	}
	if len(*asked) != 0 {
		t.Errorf("asked %d times before refusing, want 0", len(*asked))
	}
}
