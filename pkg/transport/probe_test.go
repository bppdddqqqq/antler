package transport

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// probeClient is an anonymous client aimed at srv, the way a test in another
// package aims one: through SetSchemeForTest, which replaces the http.Client
// wholesale -- so whatever stops Probe following a redirect has to survive
// that.
func probeClient(t *testing.T, srv *httptest.Server, kind string, o Options) *Client {
	t.Helper()
	host := strings.TrimPrefix(srv.URL, "http://")
	c := Anonymous(config.Target{Name: "probe", Kind: kind, Host: host}, o)
	c.SetSchemeForTest("http", srv.Client())
	return c
}

// seen records every request a test server answered, for a test to say what
// did and did not reach it.
type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (s *seen) add(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, r)
}

func (s *seen) all() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*http.Request(nil), s.reqs...)
}

// A probe goes to hosts nobody has stored a credential for, and to ones
// somebody has: whatever the source's kind would pick as a scheme, no
// credential of any kind leaves with it.
func TestAnAnonymousClientSendsNoCredential(t *testing.T) {
	for _, kind := range []string{"jira", "gitlab", "github", "confluence", "jira-cloud"} {
		t.Run(kind, func(t *testing.T) {
			resetLimitersForTest()
			var got http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Clone()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			ans, err := probeClient(t, srv, kind, Options{}).Probe(context.Background(), "/x")
			if err != nil {
				t.Fatal(err)
			}
			if ans.Status != http.StatusOK {
				t.Fatalf("status %d", ans.Status)
			}
			for _, h := range []string{"Authorization", "PRIVATE-TOKEN", "Cookie"} {
				if v := got.Get(h); v != "" {
					t.Errorf("an anonymous probe sent %s: %q", h, v)
				}
			}
			if got.Get("Accept") != "application/json" {
				t.Errorf("Accept = %q", got.Get("Accept"))
			}
		})
	}
}

// Data Center answers a path it does not serve with a same-host redirect to
// its login page (measured: tests/fixtures/setup-detect/answers.json). The
// JSON path would follow it, read the login page, and blame the VPN; a probe
// reports the redirect and goes no further.
func TestProbeNeverFollowsARedirect(t *testing.T) {
	resetLimitersForTest()
	var s seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		if r.URL.Path == "/rest/api/3/serverInfo" {
			w.Header().Set("Location", "/login.jsp?permissionViolation=true")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!DOCTYPE html><html>login</html>"))
	}))
	defer srv.Close()
	ans, err := probeClient(t, srv, "jira", Options{}).Probe(context.Background(), "/rest/api/3/serverInfo")
	if err != nil {
		t.Fatal(err)
	}
	if ans.Status != http.StatusFound || ans.Location != "/login.jsp?permissionViolation=true" {
		t.Fatalf("answer = %d, Location %q", ans.Status, ans.Location)
	}
	for _, r := range s.all() {
		if r.URL.Path == "/login.jsp" {
			t.Fatal("the probe followed the redirect to the login page")
		}
	}
	if n := len(s.all()); n != 1 {
		t.Fatalf("%d requests reached the server, want 1", n)
	}
}

// A 404 is the host's answer, not a failure to get one, and its body is what
// tells Bitbucket's HTML page (no such API) from a sign-in portal.
func TestProbeReturnsA404WithItsBody(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body>not here</body></html>"))
	}))
	defer srv.Close()
	ans, err := probeClient(t, srv, "jira", Options{}).Probe(context.Background(), "/rest/api/2/serverInfo")
	if err != nil {
		t.Fatalf("a 404 is an answer, not an error: %v", err)
	}
	if ans.Status != http.StatusNotFound || !bytes.HasPrefix(ans.Body, []byte("<!DOCTYPE")) {
		t.Fatalf("answer = %d %q", ans.Status, ans.Body)
	}
	if ans.ContentType != "text/html;charset=UTF-8" {
		t.Errorf("content type %q", ans.ContentType)
	}
	if ans.Location != "" {
		t.Errorf("a 404 carries no Location, got %q", ans.Location)
	}
}

// A 401 likewise: Jira Data Center with anonymous access off answers
// serverInfo so, and the classifier reads it as Data Center.
func TestProbeReturnsA401AsAnAnswer(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Client must be authenticated to access this resource."}`))
	}))
	defer srv.Close()
	ans, err := probeClient(t, srv, "jira", Options{}).Probe(context.Background(), "/rest/api/2/serverInfo")
	if err != nil {
		t.Fatalf("a 401 is an answer, not an error: %v", err)
	}
	if ans.Status != http.StatusUnauthorized || !bytes.Contains(ans.Body, []byte("authenticated")) {
		t.Fatalf("answer = %d %q", ans.Status, ans.Body)
	}
}

// The body is capped: a probe reads a classifier's worth, never a page.
func TestProbeCapsTheBody(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(bytes.Repeat([]byte("x"), 200<<10))
	}))
	defer srv.Close()
	ans, err := probeClient(t, srv, "jira", Options{}).Probe(context.Background(), "/x")
	if err != nil {
		t.Fatal(err)
	}
	if len(ans.Body) != 64<<10 {
		t.Fatalf("body %d bytes, want the 64 KiB cap", len(ans.Body))
	}
}

// A query travels with the path, as the Confluence probe needs.
func TestProbeKeepsTheQuery(t *testing.T) {
	resetLimitersForTest()
	var uri string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uri = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	if _, err := probeClient(t, srv, "confluence", Options{}).Probe(context.Background(), "/wiki/rest/api/space?limit=1"); err != nil {
		t.Fatal(err)
	}
	if uri != "/wiki/rest/api/space?limit=1" {
		t.Fatalf("request URI %q", uri)
	}
}

// A client that holds a credential never probes: Probe sends to hosts a person
// named in passing, and the anonymous client is what guarantees nothing of
// theirs goes with it.
func TestProbeRefusesAClientWithACredential(t *testing.T) {
	resetLimitersForTest()
	var s seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	_, err := c.Probe(context.Background(), "/x")
	if err == nil || !strings.Contains(err.Error(), "runs only on transport.Anonymous") {
		t.Fatalf("err = %v", err)
	}
	if n := len(s.all()); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}
}

// A recorded answer is not the server's, so a probe asks the live one or
// nothing.
func TestProbeRefusesUnderReplay(t *testing.T) {
	_, err := Anonymous(config.Target{Name: "probe", Kind: "jira", Host: "jira.example.com"}, Options{Replay: t.TempDir()}).
		Probe(context.Background(), "/rest/api/2/serverInfo")
	if err == nil || !strings.Contains(err.Error(), "ANTLER_HTTP_REPLAY") {
		t.Fatalf("err = %v", err)
	}
	_, err = Anonymous(config.Target{Name: "probe", Kind: "jira", Host: "jira.example.com"}, Options{Record: t.TempDir()}).
		Probe(context.Background(), "/rest/api/2/serverInfo")
	if err == nil || !strings.Contains(err.Error(), "ANTLER_HTTP_RECORD") {
		t.Fatalf("err = %v", err)
	}
}

// No answer at all is the one error.
func TestProbeReportsNoAnswerAsAnError(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	c := probeClient(t, srv, "jira", Options{})
	srv.Close()
	if _, err := c.Probe(context.Background(), "/x"); err == nil {
		t.Fatal("a closed server answered")
	}
}
