package githubv3

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func TestTheNewestCommentsAreReadFromTheEnd(t *testing.T) {
	for _, n := range []int{0, 2, 3, 4, 7, 9} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			page = max(page, 1)
			if last := (n + per - 1) / per; last > page {
				w.Header().Set("Link", fmt.Sprintf(`<http://x/c?per_page=%d&page=%d>; rel="next", <http://x/c?per_page=%d&page=%d>; rel="last"`, per, page+1, per, last))
			}
			w.Header().Set("Content-Type", "application/json")
			var all []string
			for i := (page-1)*per + 1; i <= min(n, page*per); i++ {
				all = append(all, fmt.Sprintf(`{"id":%d,"body":"# b"}`, i))
			}
			fmt.Fprintf(w, "[%s]", strings.Join(all, ","))
		}))
		c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
			secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
		if err != nil {
			t.Fatal(err)
		}
		c.SetSchemeForTest("http", srv.Client())
		got, total, err := New(c, "gh", []string{"o/r"}).NewestComments(context.Background(), "o/r#1", 3)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, x := range got {
			ids = append(ids, x.ID)
			if x.Body.Source != "# b" || x.Body.Text() == "# b" {
				t.Errorf("the source is %q beside %q", x.Body.Source, x.Body.Text())
			}
		}
		want := []string{}
		for i := max(1, n-2); i <= n; i++ {
			want = append(want, strconv.Itoa(i))
		}
		if total != n || !slices.Equal(ids, want) {
			t.Errorf("of %d: %v, total %d", n, ids, total)
		}
	}
}
