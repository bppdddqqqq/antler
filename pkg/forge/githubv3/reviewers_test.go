package githubv3

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// collaboratorHarness serves `total` collaborators, paged by page and
// per_page as GitHub pages them -- 30 a page unasked, at most 100 -- with a
// Link rel="next" while more follow. total < 0 is a listing that never ends.
func collaboratorHarness(t *testing.T, total int) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per <= 0 {
			per = 30
		}
		per = min(per, 100)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		var users []string
		for i := (page - 1) * per; i < page*per && (total < 0 || i < total); i++ {
			users = append(users, fmt.Sprintf(`{"login": "user%d", "type": "User"}`, i))
		}
		if total < 0 || page*per < total {
			w.Header().Set("Link", fmt.Sprintf(`<http://x/collaborators?page=%d>; rel="next"`, page+1))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "[%s]", strings.Join(users, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}

// D7: Reviewers read the first page of collaborators, thirty unasked, so a
// repository with more had reviewer candidates missing with nothing said.
func TestReviewersReadsEveryPageOfCollaborators(t *testing.T) {
	a, asked := collaboratorHarness(t, 130)
	users, err := a.Reviewers(context.Background(), forge.ParseRepoRef("o/r"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 130 || users[129].Name != "user129" {
		t.Fatalf("got %d candidates, want all 130 (asked %v)", len(users), *asked)
	}
	if len(*asked) != 2 || !strings.Contains((*asked)[0], "per_page=100") {
		t.Errorf("asked %v, want two pages of GitHub's largest", *asked)
	}
}

// A listing past the page cap is refused by name rather than answered with
// the part that was read, which would read as the whole.
func TestReviewersPastThePageCapIsRefused(t *testing.T) {
	a, asked := collaboratorHarness(t, -1)
	_, err := a.Reviewers(context.Background(), forge.ParseRepoRef("o/r"), nil)
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err = %v, want a refusal naming the cap", err)
	}
	if len(*asked) != collaboratorPages {
		t.Errorf("asked %d pages, want the cap, %d", len(*asked), collaboratorPages)
	}
}
