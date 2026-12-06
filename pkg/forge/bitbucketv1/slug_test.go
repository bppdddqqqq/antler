package bitbucketv1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type recordedSend struct {
	method, path string
	body         any
}

type recordingSender struct {
	mu   sync.Mutex
	sent []recordedSend
	// dryRun answers as the command line's sender does under --dry-run:
	// nothing sent, no body.
	dryRun bool
}

func (r *recordingSender) Send(_ context.Context, method, path string, _ url.Values, body any) ([]byte, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, recordedSend{method, path, body})
	if r.dryRun {
		return nil, false, nil
	}
	return []byte(`{"status":"APPROVED"}`), true, nil
}

// slugFixture is what the server knows about the credential's user: the pull
// request's own document, and the directory's answer to the filtered lookup.
type slugFixture struct {
	login string
	// pr is the pull request's document; "" answers {} (lists nobody).
	pr string
	// users is the directory's pages, the first at start 0; each page after
	// the first is asked for by the nextPageStart the one before named.
	users []string
	// usersStatus, when set, is the directory's answer instead of a page.
	usersStatus int
}

// slugServer answers the login header, the pull request and the directory
// lookup, counting the lookups so a test can say how often the directory was
// asked.
func slugServer(t *testing.T, f slugFixture) (*Adapter, *recordingSender, *int) {
	t.Helper()
	lookups := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-AUSERNAME", url.QueryEscape(f.login))
		switch {
		case r.URL.Path == "/rest/api/1.0/users":
			*lookups++
			if got := r.URL.Query().Get("filter"); got != f.login {
				t.Errorf("the directory was filtered by %q, want the login %q", got, f.login)
			}
			if f.usersStatus != 0 {
				w.WriteHeader(f.usersStatus)
				_, _ = w.Write([]byte(`{"errors":[{"message":"no"}]}`))
				return
			}
			start, _ := strconv.Atoi(r.URL.Query().Get("start"))
			for i, p := range f.users {
				if pageStart(f.users, i) == start {
					_, _ = w.Write([]byte(p))
					return
				}
			}
			_, _ = w.Write([]byte(`{"values":[],"isLastPage":true}`))
		case strings.HasSuffix(r.URL.Path, "/pull-requests/7") && f.pr != "":
			_, _ = w.Write([]byte(f.pr))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	s := &recordingSender{}
	return NewWriter(c, "code.example.invalid", "test-code", s), s, lookups
}

// pageStart is the start a page of the fixture answers: the sum of the
// lengths of the pages before it, as Bitbucket counts.
func pageStart(pages []string, i int) int {
	n := 0
	for _, p := range pages[:i] {
		n += strings.Count(p, `"name"`)
	}
	return n
}

func review(t *testing.T, a *Adapter, status string) error {
	t.Helper()
	_, err := a.Review(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "7", status)
	return err
}

func sentPath(t *testing.T, s *recordingSender) string {
	t.Helper()
	if len(s.sent) != 1 {
		t.Fatalf("sent %d requests, want 1: %+v", len(s.sent), s.sent)
	}
	return s.sent[0].path
}

func notesOf(a *Adapter) string { return strings.Join(a.TakeWriteNotes(), "\n") }

// The participants endpoint names its path segment userSlug (the vendored
// spec), and a slug is not a login: an e-mail-style login has its @ and
// punctuation rewritten. So the slug is the server's own answer, never a
// string rule applied to the login.
func TestAReviewAddressesTheParticipantBySlugNotLogin(t *testing.T) {
	users := `{"values":[
	  {"name":"j.doe@corp.example","slug":"j.doe_corp.example"},
	  {"name":"j.doe@corp.example.other","slug":"wrong"}],"isLastPage":true}`
	for _, status := range []string{"approved", "needs-work", "unapproved"} {
		a, s, _ := slugServer(t, slugFixture{login: "j.doe@corp.example", users: []string{users}})
		if err := review(t, a, status); err != nil {
			t.Fatal(err)
		}
		if p := sentPath(t, s); !strings.HasSuffix(p, "/pull-requests/7/participants/j.doe_corp.example") {
			t.Fatalf("%s: sent %s, want the slug in the participants path", status, p)
		}
	}
}

// (a) The pull request lists its reviewers and participants with their
// slugs, so the common case -- a reviewer approving -- needs no directory
// read at all. The login is matched against user.name; another participant's
// slug is never taken.
func TestAReviewTakesTheSlugFromThePullRequestsOwnParticipants(t *testing.T) {
	pr := `{"id":7,"state":"OPEN",
	  "author":{"user":{"name":"someone.else","slug":"someone.else"}},
	  "reviewers":[{"user":{"name":"other.dev","slug":"other.dev"}},
	               {"user":{"name":"j.doe@corp.example","slug":"j.doe_corp.example"}}],
	  "participants":[]}`
	a, s, lookups := slugServer(t, slugFixture{login: "j.doe@corp.example", pr: pr})
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/j.doe_corp.example") {
		t.Fatalf("sent %s, want the slug the pull request lists", p)
	}
	if *lookups != 0 {
		t.Errorf("the directory was asked %d times though the pull request named the slug", *lookups)
	}
	if n := notesOf(a); n != "" {
		t.Errorf("a slug read off the pull request was noted: %q", n)
	}

	// A participant who is not a reviewer counts the same.
	pr = `{"id":7,"reviewers":[],"participants":[{"user":{"name":"J.Doe","slug":"j.doe"}}]}`
	a, s, lookups = slugServer(t, slugFixture{login: "j.doe", pr: pr})
	if err := review(t, a, "needs-work"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/j.doe") || *lookups != 0 {
		t.Fatalf("sent %s after %d lookups, want the participant's slug and none", p, *lookups)
	}
}

// (b) filter is a substring match over name, display name and e-mail, so a
// short login can have its own record past the first page. The walk follows
// nextPageStart until it finds the exact login.
func TestAReviewFindsTheSlugOnALaterPageOfTheDirectory(t *testing.T) {
	page1 := `{"values":[{"name":"a.devon","slug":"a.devon"},{"name":"ba.dev","slug":"ba.dev"}],
	  "isLastPage":false,"nextPageStart":2}`
	page2 := `{"values":[{"name":"a.dev","slug":"a.dev_slug"}],"isLastPage":true}`
	a, s, lookups := slugServer(t, slugFixture{login: "a.dev", users: []string{page1, page2}})
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/a.dev_slug") {
		t.Fatalf("sent %s, want the slug from the second page", p)
	}
	if *lookups != 2 {
		t.Errorf("the directory was asked %d times, want 2 pages", *lookups)
	}
	if n := notesOf(a); n != "" {
		t.Errorf("a slug the directory gave was noted: %q", n)
	}
}

// An exact login on a later page wins over a case-folded one on an earlier
// page: logins are case-insensitive on the server, but the exact record is
// the one that is ours when both exist.
func TestAnExactLoginOnALaterPageWinsOverACaseFoldedOne(t *testing.T) {
	page1 := `{"values":[{"name":"A.Dev","slug":"folded"}],"isLastPage":false,"nextPageStart":1}`
	page2 := `{"values":[{"name":"a.dev","slug":"exact"}],"isLastPage":true}`
	a, s, _ := slugServer(t, slugFixture{login: "a.dev", users: []string{page1, page2}})
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/exact") {
		t.Fatalf("sent %s, want the exact record's slug", p)
	}

	a, s, _ = slugServer(t, slugFixture{login: "a.dev", users: []string{page1}})
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/folded") {
		t.Fatalf("sent %s, want the case-folded record when it is the only one", p)
	}
}

func TestTheSlugIsAskedForOncePerClient(t *testing.T) {
	a, _, lookups := slugServer(t, slugFixture{login: "a.dev", users: []string{`{"values":[{"name":"a.dev","slug":"a.dev"}],"isLastPage":true}`}})
	for i := 0; i < 3; i++ {
		if err := review(t, a, "approved"); err != nil {
			t.Fatal(err)
		}
	}
	if *lookups != 1 {
		t.Fatalf("the directory was asked %d times, want 1", *lookups)
	}
}

// (c) A login neither the pull request nor the directory lists is addressed
// by the login itself, as every review was before the slug lookup existed,
// and the fallback is noted. That is safe: the endpoint sets only the
// caller's own status, so a wrong segment can only be refused, never land on
// somebody else. Refusing here broke a verdict that used to work for every
// account whose slug is its login.
func TestAReviewFallsBackToTheLoginWhenNothingNamesItsSlug(t *testing.T) {
	a, s, _ := slugServer(t, slugFixture{login: "a.dev",
		users: []string{`{"values":[{"name":"someone.else","slug":"someone.else"}],"isLastPage":true}`}})
	if err := review(t, a, "approved"); err != nil {
		t.Fatalf("a review with no slug to be found was refused: %v", err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/pull-requests/7/participants/a.dev") {
		t.Fatalf("sent %s, want the login as the segment", p)
	}
	if n := notesOf(a); !strings.Contains(n, `"a.dev"`) || !strings.Contains(n, "login") {
		t.Fatalf("notes = %q, want one naming the login and the fallback", n)
	}
	if n := notesOf(a); n != "" {
		t.Errorf("a note was handed out twice: %q", n)
	}
}

// A directory that will not answer -- a 403 from a PAT without the
// permission, a 401, a 404 -- is the same fallback, and its 401 in
// particular must not read as "the PAT is invalid or expired": the PAT
// just read the pull request, and the review may well go through.
func TestAReviewFallsBackToTheLoginWhenTheDirectoryRefuses(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusUnauthorized, http.StatusNotFound} {
		a, s, _ := slugServer(t, slugFixture{login: "a.dev", usersStatus: code})
		if err := review(t, a, "approved"); err != nil {
			t.Fatalf("HTTP %d from the directory refused the review: %v", code, err)
		}
		if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/a.dev") {
			t.Fatalf("HTTP %d: sent %s, want the login as the segment", code, p)
		}
		n := notesOf(a)
		if !strings.Contains(n, strconv.Itoa(code)) || !strings.Contains(n, `"a.dev"`) {
			t.Errorf("HTTP %d: notes = %q, want the status and the login", code, n)
		}
		if strings.Contains(n, "invalid or expired") {
			t.Errorf("HTTP %d: the directory's refusal reads as a bad PAT: %q", code, n)
		}
	}
}

// Any other failure of the directory is still an error: a 500 or an HTML
// portal says the server cannot be trusted to have answered, which is not
// "this account has no slug".
func TestAReviewStillRefusesOnADirectoryFailureThatIsNotAnAnswer(t *testing.T) {
	a, s, _ := slugServer(t, slugFixture{login: "a.dev", usersStatus: http.StatusInternalServerError})
	if err := review(t, a, "approved"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v, want the 500", err)
	}
	if len(s.sent) != 0 {
		t.Fatalf("a request was sent: %+v", s.sent)
	}
}

// The dry run asks the same questions and shows the path it settled on: the
// sender sees the slug's path (or the login's, with the note) whether or not
// anything is sent.
func TestADryRunReviewShowsTheChosenPath(t *testing.T) {
	pr := `{"id":7,"reviewers":[{"user":{"name":"a.dev","slug":"a.dev_slug"}}]}`
	a, s, _ := slugServer(t, slugFixture{login: "a.dev", pr: pr})
	s.dryRun = true
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/a.dev_slug") {
		t.Fatalf("dry run sent %s, want the slug's path", p)
	}

	a, s, _ = slugServer(t, slugFixture{login: "a.dev", usersStatus: http.StatusForbidden})
	s.dryRun = true
	if err := review(t, a, "approved"); err != nil {
		t.Fatal(err)
	}
	if p := sentPath(t, s); !strings.HasSuffix(p, "/participants/a.dev") || notesOf(a) == "" {
		t.Fatalf("dry run sent %s with no note, want the login's path and the note", p)
	}
}
