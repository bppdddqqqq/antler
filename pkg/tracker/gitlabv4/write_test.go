package gitlabv4

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// recorder is a Sender that keeps the request instead of sending it.
//
// The adapter's job is to decide what request a write is made of, so that is
// what these tests read. `--dry-run` cannot stand in: it prints the body a
// command built and not the request, so a wrong method or path is invisible
// to it.
type recorder struct {
	method, path string
	query        url.Values
	body         any
	reply        []byte
	sent         bool
}

func (r *recorder) Send(_ context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	r.method, r.path, r.query, r.body, r.sent = method, path, q, body, true
	if r.reply == nil {
		r.reply = []byte(`{"iid":42,"state":"opened"}`)
	}
	return r.reply, true, nil
}

func (r *recorder) bodyJSON(t *testing.T) map[string]any {
	t.Helper()
	raw, err := json.Marshal(r.body)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("body is not an object: %s", raw)
	}
	return m
}

// writer is an adapter with a recording sender, and a directory that
// resolves one login.
func writer(t *testing.T) (*Adapter, *recorder) {
	t.Helper()
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/users") {
			if r.URL.Query().Get("username") == "a.dev" {
				_, _ = w.Write([]byte(`[{"id":77,"username":"a.dev"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(oneIssue))
	})
	rec := &recorder{}
	a.sender = rec
	return a, rec
}

func TestTheGitLabWritesBuildTheMeasuredRequests(t *testing.T) {
	for _, c := range []struct {
		name   string
		run    func(a *Adapter) error
		method string
		path   string
		body   string
	}{
		{
			name:   "comment",
			run:    func(a *Adapter) error { _, err := a.Comment(ctx(), "acme/widgets#42", "hello"); return err },
			method: "POST", path: "/api/v4/projects/acme%2Fwidgets/issues/42/notes",
			body: `{"body":"hello"}`,
		},
		{
			// Measured: assignees are NUMERIC IDS, so the login is resolved
			// first. Sending the login would 400.
			name:   "assign resolves the login to an id",
			run:    func(a *Adapter) error { to := "a.dev"; _, err := a.Assign(ctx(), "acme/widgets#42", &to); return err },
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"assignee_ids":[77]}`,
		},
		{
			name:   "unassign sends an empty list",
			run:    func(a *Adapter) error { _, err := a.Assign(ctx(), "acme/widgets#42", nil); return err },
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"assignee_ids":[]}`,
		},
		{
			// GitLab's word is subscribe, and BOTH halves are a POST -- there
			// is no DELETE here, unlike Jira's watcher removal.
			name:   "watch subscribes",
			run:    func(a *Adapter) error { _, err := a.Watch(ctx(), "acme/widgets#42", "me", true); return err },
			method: "POST", path: "/api/v4/projects/acme%2Fwidgets/issues/42/subscribe",
		},
		{
			name:   "unwatch unsubscribes, also a POST",
			run:    func(a *Adapter) error { _, err := a.Watch(ctx(), "acme/widgets#42", "me", false); return err },
			method: "POST", path: "/api/v4/projects/acme%2Fwidgets/issues/42/unsubscribe",
		},
		{
			// Measured, and the field that matters: `state_event`, not
			// `state`. Sending `state` is answered with a 400 naming every
			// parameter GitLab would have taken.
			name: "transition closes with state_event",
			run: func(a *Adapter) error {
				_, err := a.Transition(ctx(), "acme/widgets#42", tracker.TransitionIntent{ID: "close"})
				return err
			},
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"state_event":"close"}`,
		},
		{
			name: "create sends labels as an array",
			run: func(a *Adapter) error {
				_, err := a.Create(ctx(), tracker.CreateIntent{
					Project: oneProject, Summary: "It broke", Labels: []string{"bug", "a,b"},
				})
				return err
			},
			method: "POST", path: "/api/v4/projects/acme%2Fwidgets/issues",
			body: `{"title":"It broke","labels":["bug","a,b"]}`,
		},
		{
			// The PUT is a patch, measured -- so an edit sends only what was
			// given and everything else is left alone.
			name: "edit sends only what was given",
			run: func(a *Adapter) error {
				s := "New title"
				_, err := a.Edit(ctx(), "acme/widgets#42", tracker.EditIntent{Summary: &s})
				return err
			},
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"title":"New title"}`,
		},
		{
			// An empty list CLEARS, measured. nil would have left them alone,
			// and the intent distinguishes the two precisely because the
			// server does.
			name: "edit with empty labels clears them",
			run: func(a *Adapter) error {
				empty := []string{}
				_, err := a.Edit(ctx(), "acme/widgets#42", tracker.EditIntent{Labels: &empty})
				return err
			},
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"labels":[]}`,
		},
		{
			name: "edit adds a label without replacing the list",
			run: func(a *Adapter) error {
				_, err := a.Edit(ctx(), "acme/widgets#42", tracker.EditIntent{AddLabels: []string{"extra"}})
				return err
			},
			method: "PUT", path: "/api/v4/projects/acme%2Fwidgets/issues/42",
			body: `{"add_labels":"extra"}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, rec := writer(t)
			if err := c.run(a); err != nil {
				t.Fatal(err)
			}
			if !rec.sent {
				t.Fatal("no request reached the sender")
			}
			if rec.method != c.method {
				t.Errorf("method %s, want %s", rec.method, c.method)
			}
			if rec.path != c.path {
				t.Errorf("path %s, want %s", rec.path, c.path)
			}
			if c.body == "" {
				if rec.body != nil {
					t.Errorf("body %v, want none", rec.body)
				}
				return
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(c.body), &want); err != nil {
				t.Fatal(err)
			}
			got := rec.bodyJSON(t)
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(want)
			if string(gb) != string(wb) {
				t.Errorf("body\n  got  %s\n  want %s", gb, wb)
			}
		})
	}
}

// The two capabilities GitLab has NOT got are absent from the type, not
// present-and-refusing.
//
// That is the whole correction: they were methods on tracker.IssueWriter for
// one commit, with this adapter refusing both, which made the shared
// interface advertise something one implementation never has. An optional
// interface says it in the type system instead, so a caller asks and gets a
// compile-time-checked no.
func TestGitLabDoesNotClaimVotesOrTypedLinksButDoesAttach(t *testing.T) {
	a, _ := writer(t)
	var w tracker.IssueWriter = a
	if _, ok := w.(tracker.IssueVoter); ok {
		t.Error("the GitLab adapter claims IssueVoter; an award emoji is a reaction, not a vote")
	}
	if _, ok := w.(tracker.IssueLinker); ok {
		t.Error("the GitLab adapter claims IssueLinker; related issues are paid-tier and untyped here")
	}
	// Attaching is the one optional writer GitLab does have: an upload plus
	// a note linking it (#188). See attach_test.go.
	if _, ok := w.(tracker.IssueAttacher); !ok {
		t.Error("the GitLab adapter does not offer IssueAttacher")
	}
}

// ...and a link asked for alongside a create is refused rather than dropped,
// because dropping it would file the ticket and silently lose the relation.
func TestALinkAlongsideACreateIsRefused(t *testing.T) {
	a, rec := writer(t)
	_, err := a.Create(ctx(), tracker.CreateIntent{
		Project: oneProject, Summary: "x",
		Links: []tracker.LinkAdd{{Type: "Blocks", Key: "acme/widgets#7"}},
	})
	if err == nil {
		t.Fatal("want a refusal")
	}
	if rec.sent {
		t.Error("the refusal filed the issue anyway")
	}
}

// A coerced Jira field payload must never be forwarded: those ids mean
// nothing here, and GitLab would answer a 400 naming a field nobody typed.
func TestAJiraFieldPayloadIsRefusedRatherThanForwarded(t *testing.T) {
	fields := jsonorder.New()
	fields.Set("customfield_10007", "something")
	for _, c := range []struct {
		name string
		run  func(a *Adapter) error
	}{
		{"create", func(a *Adapter) error {
			_, err := a.Create(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "x", Fields: fields})
			return err
		}},
		{"edit", func(a *Adapter) error {
			_, err := a.Edit(ctx(), "acme/widgets#42", tracker.EditIntent{Fields: fields})
			return err
		}},
		{"transition", func(a *Adapter) error {
			_, err := a.Transition(ctx(), "acme/widgets#42", tracker.TransitionIntent{ID: "close", Fields: fields})
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, rec := writer(t)
			err := c.run(a)
			if err == nil || !strings.Contains(err.Error(), "field") {
				t.Errorf("got %v, want a refusal naming --field", err)
			}
			if rec.sent {
				t.Errorf("the refusal sent %s %s", rec.method, rec.path)
			}
		})
	}
}

// A login the directory will not confirm is REFUSED, not dropped -- the
// opposite of the forge adapter's reviewer rule, because dropping the only
// assignee turns the command into a no-op that reports success.
func TestAnUnknownAssigneeIsRefusedNotDropped(t *testing.T) {
	a, rec := writer(t)
	who := "nobody.here"
	_, err := a.Assign(ctx(), "acme/widgets#42", &who)
	if err == nil {
		t.Fatal("want a refusal")
	}
	if !strings.Contains(err.Error(), who) {
		t.Errorf("refusal %q does not name the login", err)
	}
	if rec.sent {
		t.Errorf("the refusal sent %s %s with %v", rec.method, rec.path, rec.body)
	}
}

// A move GitLab has no vocabulary for is refused by name, with the two that
// exist -- rather than sent and answered with a 400 about state_event.
func TestATransitionGitLabCannotMakeIsRefusedByName(t *testing.T) {
	a, rec := writer(t)
	_, err := a.Transition(ctx(), "acme/widgets#42", tracker.TransitionIntent{To: "In Review"})
	if err == nil {
		t.Fatal("want a refusal")
	}
	if !strings.Contains(err.Error(), "closed or reopened") {
		t.Errorf("refusal %q does not name the two moves", err)
	}
	if rec.sent {
		t.Error("the refusal sent a request")
	}
}

// An adapter built for reads cannot write. The gate is the only way to the
// server, so no Sender means no request, rather than a request that skipped
// it.
func TestAReadOnlyAdapterRefusesEveryWrite(t *testing.T) {
	a, _ := body(t, []string{oneProject}, oneIssue)
	if _, err := a.Comment(ctx(), "acme/widgets#42", "x"); err == nil {
		t.Error("a read-only adapter wrote a comment")
	}
}

func ctx() context.Context { return context.Background() }
