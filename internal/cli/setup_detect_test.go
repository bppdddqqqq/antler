package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// httpAnswer is one canned answer a detectServer gives.
type httpAnswer struct {
	Status                      int
	ContentType, Location, Body string
	// Auth is the Authorization header a signed-in read must carry: a
	// request without it is answered 401, as the server would. Empty is an
	// anonymous probe's answer, and a request carrying any credential to one
	// fails the test -- naming the request, never the value.
	Auth string
}

// fakeHosts is every hostname served from one httptest server.
type fakeHosts struct {
	Client *http.Client
	Seen   func() []*http.Request
}

// detectServer serves every hostname a test names from one httptest server:
// its client dials the server whatever the URL's host, and the handler routes
// on the Host header and the request URI, so a test uses the example
// hostnames the classifier's rules depend on (*.atlassian.net among them). A
// pair the test did not list fails it: a request nobody expected is the
// finding.
func detectServer(t *testing.T, answers map[[2]string]httpAnswer) *fakeHosts {
	t.Helper()
	var mu sync.Mutex
	var seen []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Clone(context.Background()))
		mu.Unlock()
		a, ok := answers[[2]string{r.Host, r.URL.RequestURI()}]
		if !ok {
			t.Errorf("unexpected request: %s %s%s", r.Method, r.Host, r.URL.RequestURI())
			w.WriteHeader(http.StatusTeapot)
			return
		}
		got := r.Header.Get("Authorization")
		switch {
		case a.Auth == "" && (got != "" || r.Header.Get("PRIVATE-TOKEN") != ""):
			t.Errorf("%s%s carried a credential to an answer that takes none", r.Host, r.URL.RequestURI())
		case a.Auth != "" && got != a.Auth:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorMessages":["You are not authenticated."]}`))
			return
		}
		if a.ContentType != "" {
			w.Header().Set("Content-Type", a.ContentType)
		}
		if a.Location != "" {
			w.Header().Set("Location", a.Location)
		}
		w.WriteHeader(a.Status)
		_, _ = w.Write([]byte(a.Body))
	}))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	return &fakeHosts{Client: client, Seen: func() []*http.Request {
		mu.Lock()
		defer mu.Unlock()
		return append([]*http.Request(nil), seen...)
	}}
}

// fixtureAnswers is tests/fixtures/setup-detect/answers.json as a
// detectServer serves it: each answer under its example hostname (the part of
// the fixture's "hosts" value before the first colon) and its path.
func fixtureAnswers(t *testing.T) map[[2]string]httpAnswer {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "setup-detect", "answers.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hosts   map[string]string `json:"hosts"`
		Answers []struct {
			Host        string          `json:"host"`
			Path        string          `json:"path"`
			Status      int             `json:"status"`
			ContentType string          `json:"contentType"`
			Location    string          `json:"location"`
			Body        string          `json:"body"`
			JSON        json.RawMessage `json:"json"`
			Text        string          `json:"text"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[[2]string]httpAnswer{}
	for _, a := range doc.Answers {
		name, _, _ := strings.Cut(doc.Hosts[a.Host], ":")
		ans := httpAnswer{Status: a.Status, ContentType: a.ContentType, Location: a.Location}
		switch a.Body {
		case "json":
			ans.Body = string(a.JSON)
		case "html":
			ans.Body = a.Text
		}
		out[[2]string{name, a.Path}] = ans
	}
	return out
}

// workspaceEnv is the Env a setup command runs on in a test: the
// configuration as it stands (a first run has no organisation to resolve, so
// the resolution's failure is carried, not returned), an in-memory vault, and
// every client aimed at srv -- or, when srv is nil, at a dialer that always
// fails, so a path that was never meant to send anything cannot reach a real
// host if a regression makes it try (M7). The caller sets up the
// configuration directory first, with profileHome; this refuses to run
// against one that is not a temporary directory, so no test can write the
// person's own.
func workspaceEnv(t *testing.T, srv *fakeHosts) *Env {
	t.Helper()
	if dir := config.UserProfileDir(); !strings.HasPrefix(dir, os.TempDir()) {
		t.Fatalf("the profile directory %s is not a temporary one; call profileHome first", dir)
	}
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	t.Setenv("ANTLER_VAULT", filepath.Join(t.TempDir(), "credentials.enc"))
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	env := &Env{
		Cfg: c, Opts: &Options{}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""),
		Store: secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc")),
	}
	if srv != nil {
		env.aimClientAtTest = func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client) }
	} else {
		env.aimClientAtTest = func(c *transport.Client) { c.SetSchemeForTest("http", noNetwork) }
	}
	return env
}

// noNetwork is a client whose every dial fails before a packet leaves.
var noNetwork = &http.Client{Transport: &http.Transport{
	DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("a test env with no server reaches no host")}
	},
}}

func stdoutOf(env *Env) string { return env.Stdout.(*bytes.Buffer).String() }

// M7: an Env built with no server is fenced, not left on the real
// transport, so a regression that makes a menu or wizard path send a request
// fails here rather than reaching a real host (the P3-C4 incident's class).
// A listener on loopback counts the connections a client opens.
func TestAnEnvWithNoServerReachesNoHost(t *testing.T) {
	profileHome(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	accepted := 0
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted++
			mu.Unlock()
			c.Close()
		}
	}()
	for _, env := range []*Env{workspaceEnv(t, nil), func() *Env { e, _ := wizardEnv(t, nil, nil, nil); return e }()} {
		d := setup.Detect(context.Background(), setup.Jira, ln.Addr().String(), env.prober())
		if d.Outcome != setup.Unreachable {
			t.Errorf("outcome %s (%s), want unreachable", d.Outcome, d.Why)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if accepted != 0 {
		t.Fatalf("a no-server env opened %d connections", accepted)
	}
}

func TestSetupDetectPrintsTheVerdictAndExitsByOutcome(t *testing.T) {
	profileHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	if err := runOn(env, setupDetectRegistration(), "detect", "jira", "https://example.atlassian.net/browse/KEY-1"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	out := stdoutOf(env)
	for _, want := range []string{
		"jira at example.atlassian.net: Atlassian Cloud (jira-cloud)\n",
		"deploymentType Cloud",
		"  /rest/api/2/serverInfo  200 application/json",
		"  /wiki/rest/api/space?limit=1  200 application/json",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}

	env = workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{
		{"jira.example.com", "/rest/api/2/serverInfo"}: {Status: 404, ContentType: "text/html", Body: "<!DOCTYPE html><html></html>"},
	}))
	err := runOn(env, setupDetectRegistration(), "detect", "jira", "jira.example.com")
	if err == nil {
		t.Fatalf("an absent Jira exited 0:\n%s", stdoutOf(env))
	}
	if out := stdoutOf(env); !strings.Contains(out, "no Jira answers at jira.example.com") {
		t.Errorf("stdout:\n%s", out)
	}

	// A same-host redirect is a question, and a question is not a failure.
	env = workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{
		{"jira.example.com", "/rest/api/2/serverInfo"}: {Status: 302, Location: "/login.jsp"},
	}))
	if err := runOn(env, setupDetectRegistration(), "detect", "jira", "jira.example.com"); err != nil {
		t.Fatalf("ask exited non-zero: %v", err)
	}
	if out := stdoutOf(env); !strings.Contains(out, "could not tell; antler setup add takes --deployment cloud or --deployment dc") ||
		!strings.Contains(out, "-> same-host redirect") {
		t.Errorf("stdout:\n%s", out)
	}
}

func TestSetupDetectJSONIsTheDetection(t *testing.T) {
	profileHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	env.Opts.JSON = true
	if err := runOn(env, setupDetectRegistration(), "detect", "jira", "example.atlassian.net"); err != nil {
		t.Fatal(err)
	}
	var d setup.Detection
	dec := json.NewDecoder(strings.NewReader(stdoutOf(env)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		t.Fatalf("not one Detection: %v\n%s", err, stdoutOf(env))
	}
	if dec.More() {
		t.Fatalf("stdout holds more than the one document:\n%s", stdoutOf(env))
	}
	if d.Outcome != setup.Found || d.Contract != "jira-cloud" || len(d.Probes) < 1 || !d.ConfluenceOnSite {
		t.Fatalf("detection %+v", d)
	}
	// A failing outcome still prints its document before exiting 1.
	env = workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{
		{"bitbucket.example.com", "/rest/api/1.0/application-properties"}: {Status: 404, ContentType: "application/json", Body: `{}`},
	}))
	env.Opts.JSON = true
	if err := runOn(env, setupDetectRegistration(), "detect", "bitbucket", "bitbucket.example.com"); err == nil {
		t.Fatal("absent exited 0")
	}
	if err := json.Unmarshal([]byte(stdoutOf(env)), &d); err != nil || d.Outcome != setup.Absent {
		t.Fatalf("%v %+v\n%s", err, d, stdoutOf(env))
	}
}

// The probe is anonymous even when the vault holds a credential for the very
// host it asks: detection runs before a source exists, against hosts a
// person only named.
func TestSetupDetectSendsNoCredential(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	if err := env.Store.Put("example-atlassian-net", transport.Credential{
		Token: "NOTAREALTOKEN", Account: "someone@example.com", Kind: transport.KindBasic,
		Host: transport.Origin("example.atlassian.net"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := runOn(env, setupDetectRegistration(), "detect", "jira", "example.atlassian.net"); err != nil {
		t.Fatal(err)
	}
	reqs := srv.Seen()
	if len(reqs) == 0 {
		t.Fatal("nothing reached the server")
	}
	for _, r := range reqs {
		for _, h := range []string{"Authorization", "PRIVATE-TOKEN", "Cookie"} {
			if v := r.Header.Get(h); v != "" {
				t.Errorf("%s%s carried %s: %q", r.Host, r.URL.RequestURI(), h, v)
			}
		}
	}
}

// Amendment 13: detection sends anonymous requests to any host its caller
// names, and an MCP read runs without a prompt -- as a tool it would let an
// agent probe the person's network unasked. Excluded from the list, and
// refused by name to a host that guesses the tool's name anyway.
func TestSetupDetectIsNotAnMCPTool(t *testing.T) {
	// Isolated, and aimed at a name that never resolves (RFC 2606), so that a
	// regression letting the call through still sends nothing anywhere.
	profileHome(t)
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	if toolNames(t)["antler_setup_detect"] {
		t.Fatal("antler_setup_detect is an MCP tool")
	}
	const why = "it sends anonymous requests to any host it is given; an agent runs it through the shell, where the person's permission flow applies"
	if excludedFromMCP["setup detect"] != why {
		t.Fatalf("setup detect is excluded for %q", excludedFromMCP["setup detect"])
	}
	if _, _, err := mcpDispatch(context.Background(), "antler_setup_detect",
		map[string]any{"product": "jira", "address": "jira.example.invalid"}); err == nil || !strings.Contains(err.Error(), "no such tool") {
		t.Fatalf("a guessed tool name ran: %v", err)
	}
}

// A host that does not answer at all exits 3, the code every antler command
// gives an unreachable host (#220), so a script retries it rather than
// reading it as a verdict; a host that answered and is not the product asked
// about stays 1. The detection is printed first either way.
func TestSetupDetectExitsThreeForAHostThatDoesNotAnswer(t *testing.T) {
	profileHome(t)
	env := workspaceEnv(t, nil)
	refused := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("connection refused")}
		},
	}}
	env.aimClientAtTest = func(c *transport.Client) { c.SetSchemeForTest("http", refused) }
	err := runOn(env, setupDetectRegistration(), "detect", "jira", "jira.example.invalid")
	if code := exitStatus(err, io.Discard); code != 3 {
		t.Fatalf("exit %d (%v), want 3", code, err)
	}
	if out := stdoutOf(env); !strings.Contains(out, "jira at jira.example.invalid: no answer") {
		t.Errorf("stdout:\n%s", out)
	}

	env = workspaceEnv(t, detectServer(t, map[[2]string]httpAnswer{
		{"jira.example.com", "/rest/api/2/serverInfo"}: {Status: 404, ContentType: "text/html", Body: "<!DOCTYPE html><html></html>"},
	}))
	err = runOn(env, setupDetectRegistration(), "detect", "jira", "jira.example.com")
	if code := exitStatus(err, io.Discard); code != 1 {
		t.Fatalf("an absent Jira exits %d, want 1", code)
	}
}

// Without an address only the two SaaS products have one to assume; every
// other product is refused before anything is sent.
func TestSetupDetectNeedsAnAddressForAServer(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	err := runOn(env, setupDetectRegistration(), "detect", "jira")
	if err == nil || !strings.Contains(err.Error(), "address") {
		t.Fatalf("err = %v", err)
	}
	if err := runOn(env, setupDetectRegistration(), "detect", "gitlab"); err != nil {
		t.Fatal(err)
	}
	if out := stdoutOf(env); !strings.Contains(out, "gitlab at gitlab.com: gitlab.com (gitlab-saas-v4)") {
		t.Errorf("stdout:\n%s", out)
	}
	// An address naming what no contract covers is refused by name, with no
	// request, and still answers --json with its document.
	env = workspaceEnv(t, srv)
	env.Opts.JSON = true
	before := len(srv.Seen())
	if err := runOn(env, setupDetectRegistration(), "detect", "github", "ghe.example.com"); err == nil {
		t.Fatal("GitHub Enterprise exited 0")
	}
	var d setup.Detection
	if err := json.Unmarshal([]byte(stdoutOf(env)), &d); err != nil || d.Outcome != setup.Unsupported ||
		!strings.Contains(d.Why, "GitHub Enterprise Server") {
		t.Fatalf("%v %+v", err, d)
	}
	if len(srv.Seen()) != before {
		t.Fatal("an unsupported address was probed")
	}
}

func TestSetupDetectAnswersForJenkins(t *testing.T) {
	profileHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	env.Opts.JSON = true
	if err := runOn(env, setupDetectRegistration(), "detect", "jenkins", "jenkins.example.com"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	var d setup.Detection
	if err := json.Unmarshal([]byte(stdoutOf(env)), &d); err != nil || d.Outcome != setup.Found || d.Contract != "jenkins-2" {
		t.Fatalf("detection %+v: %v\n%s", d, err, stdoutOf(env))
	}

	// GitHub Actions is Unsupported without a request: it reads with GitHub's
	// token, so there is nothing to ask a server.
	before := len(srv.Seen())
	env = workspaceEnv(t, srv)
	env.Opts.JSON = true
	err := runOn(env, setupDetectRegistration(), "detect", "actions")
	if err == nil {
		t.Fatalf("actions exited 0:\n%s", stdoutOf(env))
	}
	var u setup.Detection
	if json.Unmarshal([]byte(stdoutOf(env)), &u) != nil || u.Outcome != setup.Unsupported {
		t.Fatalf("detection %+v\n%s", u, stdoutOf(env))
	}
	if n := len(srv.Seen()); n != before {
		t.Errorf("detect actions sent %d requests", n-before)
	}
}
