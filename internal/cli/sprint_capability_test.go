package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every tracker must DECIDE about a sprint, and its declaration and its
// behaviour must agree -- the code adapters' reviewer and author-mine walks,
// for the issues role (#151).
//
// The section loader reads the declaration and `antler issues --sprint` reads the
// behaviour. Undeclared-and-answered is #145's defect: GitHub read no Sprint
// field, so the flag returned the whole list under a title claiming it was
// narrowed. Declared-and-refused would drop a Jira organisation's sprint
// section for nothing. An undeclared tracker must refuse before any request.
//
// Jira answers a sprint in JQL (`sprint in openSprints()`), which the callers
// that speak JQL build -- so for it "not refused" is the whole of what Search
// itself can be asked here.
func TestEveryTrackerDecidesAboutSprint(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Issues == nil {
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				// An empty page in either shape: GitHub and GitLab list an
				// array, Jira wraps its issues in an object. Which one a given
				// adapter can decode does not matter -- only whether it
				// refused first.
				if strings.Contains(r.URL.Path, "/rest/api/") {
					_, _ = w.Write([]byte(`{"issues":[],"total":0}`))
					return
				}
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()

			cl, err := transport.New(config.Target{
				Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
				CredentialKey: "k", Kind: c.Kind,
			}, secret.Credentials(secret.Fake{"k": "NOTAREALTOKEN"}), transport.Options{})
			if err != nil {
				t.Fatal(err)
			}
			cl.SetSchemeForTest("http", srv.Client())

			a := c.Issues(pkgclient.Deps{
				Client:   cl,
				Source:   config.Source{Name: "src", Kind: c.Kind, Host: "issues.example.invalid"},
				Contract: c,
				Projects: []string{"acme/widgets"},
			})
			declared := a.Capabilities().Can(tracker.FeatureSprint)
			_, _, err = a.Search(context.Background(), tracker.Query{Project: "acme/widgets", Sprint: true}, 5)
			// Both refusals say "this tracker has no sprint"; there is no
			// typed error for it, so the sentence is what is graded.
			refused := err != nil && strings.Contains(err.Error(), "has no sprint")
			switch {
			case declared && refused:
				t.Fatalf("%s declares %q and then refuses it: %v", c.ID, tracker.FeatureSprint, err)
			case !declared && !refused:
				t.Fatalf("%s neither declares %q nor refuses a sprint by name (err = %v, asked %v). "+
					"Decide: declare it and answer it, or refuse Query.Sprint before any request",
					c.ID, tracker.FeatureSprint, err, asked)
			}
			if refused && len(asked) != 0 {
				t.Errorf("%s asked %v before refusing", c.ID, asked)
			}
		})
	}
	// jira-dc-11, jira-cloud, gitlab-saas-v4, github-cloud today.
	if checked < 4 {
		t.Fatalf("only %d trackers were checked; the contract table has more than that", checked)
	}
}
