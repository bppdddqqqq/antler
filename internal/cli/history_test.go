package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// commitPages is one page of two commits per code-host kind, in that host's
// OWN order with its own word for "there is a next page" -- the measured
// shapes of 2026-10-12, cut down. Bitbucket and GitLab answer newest first,
// GitHub oldest first; the model promises oldest first whatever the host.
var commitPages = map[string]struct {
	body   string
	header [2]string
}{
	"bitbucket": {body: `{"values":[
		{"id":"bbbb2222","displayId":"bbbb222","message":"second","authorTimestamp":1790000060000,"author":{"name":"a"}},
		{"id":"aaaa1111","displayId":"aaaa111","message":"first","authorTimestamp":1790000000000,"author":{"name":"a"}}
	],"isLastPage":false}`},
	"gitlab": {body: `[
		{"id":"bbbb2222","short_id":"bbbb222","message":"second","authored_date":"2026-09-01T10:01:00.000+02:00","author_name":"A"},
		{"id":"aaaa1111","short_id":"aaaa111","message":"first","authored_date":"2026-09-01T10:00:00.000+02:00","author_name":"A"}
	]`, header: [2]string{"X-Next-Page", "2"}},
	"github": {body: `[
		{"sha":"aaaa1111","commit":{"message":"first","author":{"name":"A","date":"2026-09-01T08:00:00Z"}},"author":{"login":"a"}},
		{"sha":"bbbb2222","commit":{"message":"second","author":{"name":"A","date":"2026-09-01T08:01:00Z"}},"author":null}
	]`, header: [2]string{"Link", `<https://api.github.com/x?page=2>; rel="next"`}},
}

// TestEveryCodeAdapterListsCommitsOldestFirst walks the contract table, so a
// code host added later has to decide about commits -- and a constructor that
// wrapped its adapter would fail the assertion rather than make `antler pr
// commits` refuse on a host that has them.
func TestEveryCodeAdapterListsCommitsOldestFirst(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		page, ok := commitPages[c.Kind]
		if !ok {
			t.Errorf("%s: no canned commit page for kind %q; add one", c.ID, c.Kind)
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if page.header[0] != "" {
					w.Header().Set(page.header[0], page.header[1])
				}
				_, _ = w.Write([]byte(page.body))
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
			a := c.Code(pkgclient.Deps{
				Client:   cl,
				Source:   config.Source{Name: "src", Kind: c.Kind, Host: "code.example.invalid"},
				Contract: c,
				Projects: []string{"PROJ/repo-one"},
			})
			lister, ok := a.(forge.CommitLister)
			if !ok {
				t.Fatalf("%s's code adapter (%T) lists no commits", c.ID, a)
			}
			commits, more, err := lister.Commits(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "7")
			if err != nil {
				t.Fatal(err)
			}
			if len(asked) != 1 || !strings.HasSuffix(asked[0], "/7/commits") {
				t.Fatalf("asked %v; want one request for pull request 7's commits", asked)
			}
			if len(commits) != 2 || commits[0].Message != "first" || commits[1].Message != "second" {
				t.Fatalf("commits = %+v; want first then second", commits)
			}
			if commits[0].When.IsZero() || commits[0].Display == "" {
				t.Fatalf("first commit = %+v; want its stamp and short id", commits[0])
			}
			if !more {
				t.Fatal("the server named a next page and more is false")
			}
		})
	}
	if checked < 3 {
		t.Fatalf("checked %d code contracts; the table has three code adapters", checked)
	}
}

// TestEveryTrackerReadsHistory is the same walk for the issues role.
func TestEveryTrackerReadsHistory(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Issues == nil {
			continue
		}
		checked++
		iss := c.Issues(pkgclient.Deps{Contract: c, Projects: []string{"PROJ/repo-one"}})
		if _, ok := iss.(tracker.HistoryReader); !ok {
			t.Errorf("%s's issues adapter (%T) reads no history", c.ID, iss)
		}
	}
	if checked < 4 {
		t.Fatalf("checked %d issue contracts; the table has more", checked)
	}
}

// The lines a field's move prints as. A short move keeps its one line; a long
// or multi-line value is printed whole -- a real 343-character Solution
// field was cut to sixty and read as nothing decided. The list that grew
// at its end, which once needed its shared prefix cut to show the change at
// all, now shows both lists entire.
func TestAHistoryMovePrintsEveryValueWhole(t *testing.T) {
	long := "Sprint 41 (M2-M6 version 6.0), Sprint 42 (M2-M6 version 6.0), Sprint 43 (M2-M6 version 6.0)"
	solution := strings.Repeat("The listing is served from the repository index. ", 7) + "Won't fix."
	for _, tc := range []struct {
		name string
		it   tracker.ChangeItem
		want []string
	}{
		{"a set field", tracker.ChangeItem{Field: "status", From: "To Do", To: "In Dev"},
			[]string{"  status: To Do -> In Dev"}},
		{"an empty side", tracker.ChangeItem{Field: "Sprint", To: "Sprint 41"},
			[]string{"  Sprint: (none) -> Sprint 41"}},
		{"a person", tracker.ChangeItem{Field: "assignee", From: "Doe, Jane (X)"},
			[]string{"  assignee: Jane Doe (X) -> (none)"}},
		{"a list that grew at its end", tracker.ChangeItem{Field: "Sprint", From: long, To: long + ", Sprint 44 (M2-M6 version 6.0)"},
			[]string{"  Sprint:", "    from: " + long, "    to: " + long + ", Sprint 44 (M2-M6 version 6.0)"}},
		{"a long value", tracker.ChangeItem{Field: "Solution", To: solution},
			[]string{"  Solution:", "    from: (none)", "    to: " + solution}},
		{"a multi-line value", tracker.ChangeItem{Field: "description", From: "one line", To: "\r\nfirst\r\n\n  indented\u2028last  \n\n"},
			[]string{"  description:", "    from: one line", "    to:", "      first", "", "        indented", "      last"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := historyItemLines(tc.it)
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// A sentence-shaped entry -- GitLab's system notes -- prints every line it
// has, not the first one cut to a hundred characters, and no line the
// command returns carries a break of its own, which the TUI's rows rely on.
func TestAHistorySentencePrintsWhole(t *testing.T) {
	text := "added 2 commits\n\n<ul><li>abc - " + strings.Repeat("x", 150) + "</li>\r\n<li>def - y</li></ul>"
	got := historyLines(tracker.Change{When: "2026-10-14T07:12:00Z", Text: text})[1:]
	want := []string{"  added 2 commits", "", "  <ul><li>abc - " + strings.Repeat("x", 150) + "</li>", "  <li>def - y</li></ul>"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, l := range got {
		if strings.ContainsAny(l, "\r\n") {
			t.Errorf("line %q holds a break", l)
		}
	}
}

// A change's stamp prints as a local minute whatever shape the tracker sent
// it in -- Jira's numeric offset, GitHub's Z, GitLab's milliseconds -- and a
// stamp nothing parses keeps the cut every other Jira stamp prints with,
// rather than failing the line or printing a zero time.
func TestAHistoryStampPrintsAsALocalMinute(t *testing.T) {
	prague := time.FixedZone("CEST", 2*60*60)
	for _, c := range []struct{ in, want string }{
		{"2026-10-14T09:12:00.000+0200", "2026-10-14 09:12"}, // Jira, already this zone
		{"2026-10-14T07:12:59.999+0000", "2026-10-14 09:12"}, // Jira, another zone
		{"2026-10-14T07:12:00Z", "2026-10-14 09:12"},         // GitHub
		{"2026-10-14T07:12:00.123Z", "2026-10-14 09:12"},     // GitLab
		{"2026-10-14T23:30:00.000-0100", "2026-10-15 02:30"}, // the day moves with the zone
		{"yesterday-ish, not a stamp at all", "yesterday-ish, not "},
		{"", ""},
	} {
		if got := historyStampIn(c.in, prague); got != c.want {
			t.Errorf("historyStampIn(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The header line carries that stamp, so the command and the TUI pane --
// which draws historyLines -- move together.
func TestAHistoryHeaderCarriesTheLocalStamp(t *testing.T) {
	c := tracker.Change{When: "2026-10-14T09:12:00.000+0200", Author: tracker.User{DisplayName: "Pat"}}
	want := historyStamp(c.When) + "  Pat"
	if got := historyLines(c)[0]; got != want {
		t.Errorf("header = %q, want %q", got, want)
	}
}
