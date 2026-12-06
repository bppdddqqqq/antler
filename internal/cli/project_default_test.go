package cli

import (
	"context"
	"fmt"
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

// A tracker that refuses a search naming no project must SAY so without being
// asked to search, because antler tui decides at load whether an issues section
// with no project can be answered (#151) -- and the answer it is given there
// has to be the one Search gives at fetch.
//
// So the walk grades agreement, for every tracker, with one project and with
// two: a tracker implementing tracker.ProjectDefaulter refuses a no-project
// Search exactly when DefaultProject does, before any request; one that does
// not implement it must actually search. The second half is what fails for an
// adapter that refuses a no-project search and never says so -- the shipped
// "Assigned to me" would then load on a multi-repo GitLab or GitHub
// organisation and refuse the moment a tab fetched it.
func TestEveryTrackerSaysWhetherItCanSearchWithNoProject(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Issues == nil {
			continue
		}
		for _, projects := range [][]string{{"acme/widgets"}, {"acme/widgets", "acme/gadgets"}} {
			checked++
			t.Run(fmt.Sprintf("%s/%d", c.ID, len(projects)), func(t *testing.T) {
				var asked []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					asked = append(asked, r.URL.Path)
					w.Header().Set("Content-Type", "application/json")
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
					Projects: projects,
				})
				// Mine rather than a bare query: it is what the shipped
				// "Assigned to me" asks, and the one no-project search every
				// tracker is otherwise expected to answer.
				_, _, searchErr := a.Search(context.Background(), tracker.Query{Mine: true}, 5)

				d, ok := a.(tracker.ProjectDefaulter)
				if !ok {
					if len(asked) == 0 {
						t.Fatalf("%s refused a search naming no project (%v) without sending it, and does not "+
							"implement tracker.ProjectDefaulter -- so antler tui cannot know at load that an "+
							"issues section with no project will be refused at fetch", c.ID, searchErr)
					}
					return
				}
				_, defaultErr := d.DefaultProject()
				switch {
				case defaultErr != nil && searchErr == nil:
					t.Fatalf("%s: DefaultProject refuses (%v) and Search answered anyway", c.ID, defaultErr)
				case defaultErr != nil && len(asked) != 0:
					t.Fatalf("%s: DefaultProject refuses and Search asked %v before refusing", c.ID, asked)
				case defaultErr == nil && len(asked) == 0:
					t.Fatalf("%s: DefaultProject has a project and Search sent nothing (err = %v)", c.ID, searchErr)
				}
			})
		}
	}
	if checked < 8 {
		t.Fatalf("only %d tracker x project-count cells were checked; four trackers, two counts each", checked)
	}
}
