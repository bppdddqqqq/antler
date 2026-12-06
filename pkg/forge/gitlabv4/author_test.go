package gitlabv4

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// whoHarness answers /api/v4/user with the credential's own login and every
// merge-request listing with an empty page, and records each request whole.
// The question these tests settle is what was SENT: GitLab answers an unknown
// parameter with 200 and the unfiltered list (#150), so a result-shaped
// assertion would pass under an adapter that sent the wrong spelling.
func whoHarness(t *testing.T, me string) (*Adapter, *[]*url.URL) {
	t.Helper()
	var asked []*url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := *r.URL
		asked = append(asked, &u)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v4/user":
			_, _ = w.Write([]byte(`{"username":"` + me + `","name":"A Developer","state":"active"}`))
		case strings.HasSuffix(r.URL.Path, "/merge_requests"):
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected request for %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// listings is every merge-request listing request, the identity lookup left out.
func listings(asked []*url.URL) []*url.URL {
	var out []*url.URL
	for _, u := range asked {
		if strings.HasSuffix(u.Path, "/merge_requests") {
			out = append(out, u)
		}
	}
	return out
}

// AuthorMine sends author_username with this adapter's own login, on every
// fetch a state makes -- including both halves of the closed pseudo-state,
// where a filter carried on one fetch alone would list every merged or every
// closed merge request as "mine".
//
// The spelling was measured on gitlab.com (#150, tests/fixtures/prfilter):
// author_username=<named login> narrowed 29 open merge requests to exactly the
// 2 that login wrote. scope=created_by_me is deliberately not what is sent;
// the per-project issues endpoint ignores scope=, and on merge requests it was
// only ever seen answering an empty list.
func TestAuthorMineSendsAuthorUsernameWithThisCredentialsOwnLogin(t *testing.T) {
	for _, tc := range []struct {
		state    string
		listings int
	}{{"open", 1}, {"merged", 1}, {"all", 1}, {"closed", 2}} {
		t.Run(tc.state, func(t *testing.T) {
			a, asked := whoHarness(t, "a.developer")
			if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"),
				forge.PRFilter{State: tc.state, AuthorMine: true}); err != nil {
				t.Fatal(err)
			}
			if (*asked)[0].Path != "/api/v4/user" {
				t.Errorf("first request = %s, want the identity lookup /api/v4/user", (*asked)[0])
			}
			got := listings(*asked)
			if len(got) != tc.listings || len(*asked) != tc.listings+1 {
				t.Fatalf("asked %v, want one identity lookup and %d listing(s)", *asked, tc.listings)
			}
			for _, l := range got {
				if v := l.Query().Get("author_username"); v != "a.developer" {
					t.Errorf("listing %s sent author_username=%q, want %q", l, v, "a.developer")
				}
				if _, sent := l.Query()["scope"]; sent {
					t.Errorf("listing %s sent scope=, which was never shown to filter anything here", l)
				}
			}
		})
	}
}

// A state the adapter will refuse costs no identity lookup: the refusal needs
// nothing but the filter.
func TestAnUnknownStateIsRefusedBeforeAuthorMinesIdentityLookup(t *testing.T) {
	a, asked := whoHarness(t, "a.developer")
	if _, err := a.PRs(context.Background(), forge.ParseRepoRef("group/project"),
		forge.PRFilter{State: "no-such-state", AuthorMine: true}); err == nil {
		t.Fatal("an unknown state was accepted")
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v, want no request at all", *asked)
	}
}
