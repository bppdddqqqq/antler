package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The TUI's two writers are the only places #88's rail is not held up by the
// compiler: there is no command behind either, so nothing but write.Confirm's
// own call inside them mints the token write.Call requires. Until this file
// existed, deleting either mint left the whole suite green -- internal/tui
// drives fakes, and tui_test.go covers registration and the isatty refusal --
// which is exactly the hole #88 exists to close, one level up.
//
// Both tests below assert the DRY-RUN half, because that is the half a test
// may drive: it reaches write.Call, is refused by the zero Approval the same
// way a send is, and prints instead of writing. Remove the write.Confirm call
// from newTUICodeWriter or from tuiIssueWriter.Assign and each fails with
// "internal error: a write reached the funnel without confirmation".

// tuiWriterHarness answers both the Bitbucket and the Jira routes a TUI write
// touches, and points a real Env at them -- the shape newPREditHarness and
// newModelHarness use, with both roles re-aimed rather than one.
type tuiWriterHarness struct {
	env  *Env
	host string // the server's authority, which a dry-run line names
	// login and users are who the credential belongs to and what the user
	// directory answers: a.dev, listed with its slug, unless a test says
	// otherwise.
	login, users string
}

func newTUIWriterHarness(t *testing.T) *tuiWriterHarness {
	t.Helper()
	return newTUIWriterHarnessWith(t, "", "")
}

// newTUIWriterHarnessWith is newTUIWriterHarness whose Jira answers
// /rest/api/2/myself with myself (when set), under the contract named (when
// set) -- which is how an assign with no login is made to ask who it is, on
// Data Center and on Cloud.
func newTUIWriterHarnessWith(t *testing.T, myself, contract string) *tuiWriterHarness {
	t.Helper()
	h := &tuiWriterHarness{login: "a.dev", users: `{"values":[{"name":"a.dev","slug":"a.dev"}]}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Who the credential belongs to: Review asks before it builds its
		// request, and Bitbucket answers it in a header.
		w.Header().Set("X-AUSERNAME", h.login)
		switch {
		case myself != "" && r.URL.Path == "/rest/api/2/myself":
			_, _ = w.Write([]byte(myself))
		case r.URL.Path == "/rest/api/1.0/users":
			// The slug Review addresses the participant by.
			_, _ = w.Write([]byte(h.users))
		case strings.Contains(r.URL.Path, "/pull-requests/"):
			_, _ = w.Write([]byte(onePRServerPayload))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "bitbucket": {"project": "OTHER", "repos": ["repo-one"]},
	  "jira": {"project": "OTHER"},
	  "targets": [
	    {"name": "bitbucket", "host": %q, "credentialKey": "svc", "kind": "bitbucket"},
	    {"name": "jira", "host": %q, "credentialKey": "svc", "kind": "jira"}
	  ]
	}`, host, host)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []config.Role{config.RoleCode, config.RoleIssues} {
		s, ok := cfg.Resolution.Source(role)
		if !ok {
			t.Fatalf("no source filled the %s role", role)
		}
		s.Host, s.CredentialKey = host, "svc"
		if role == config.RoleIssues && contract != "" {
			s.Contract = contract
		}
		cfg.Resolution.Roles[role] = s
	}
	h.host, h.env = host, &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// The Jira half: tuiIssueWriter.Assign mints its own approval, because the
// modal is the confirmation and no command ran.
func TestTheTUIsIssueWriteMintsItsOwnApproval(t *testing.T) {
	h := newTUIWriterHarness(t)
	w, buf, err := h.env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Assign(context.Background(), "OTHER-1", "a.dev"); err != nil {
		t.Fatalf("the TUI's Jira write was refused by the funnel: %v", err)
	}
	if !strings.Contains(buf.String(), "[dry-run] PUT ") ||
		!strings.Contains(buf.String(), "[dry-run] nothing was sent.") {
		t.Fatalf("the modal would have no dry-run to show:\n%s", buf.String())
	}
}

// The code-host half: newTUICodeWriter mints for the sender it builds. This
// is the path that had no mint at all when the token landed -- every TUI
// approve, merge and comment would have been refused at runtime while the
// suite stayed green.
func TestTheTUIsCodeWriteMintsItsOwnApproval(t *testing.T) {
	h := newTUIWriterHarness(t)
	w, buf, err := h.env.newTUICodeWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Review(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "932", "approved"); err != nil {
		t.Fatalf("the TUI's code write was refused by the funnel: %v", err)
	}
	if !strings.Contains(buf.String(), "[dry-run] PUT ") ||
		!strings.Contains(buf.String(), "[dry-run] nothing was sent.") {
		t.Fatalf("the modal would have no dry-run to show:\n%s", buf.String())
	}
}

// Follow-up 6: a on a GitLab issue row assigns through GitLab's own write --
// the tracker's IssueWriter, as antler issue assign does -- and never sends
// Jira's /rest/api/2 route to a GitLab host.
func TestTheTUIsAssignSpeaksTheTrackersOwnWrite(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, _, _ := multiorgEnvWith(t, "", map[string]http.HandlerFunc{
		"gitlab.inhouse.example GET /api/v4/users": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"id":5,"username":"house.me"}]`))
		},
	})
	w, buf, err := env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Assign(context.Background(), "inhouse/app#1", "house.me"); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	got := buf.String()
	for _, want := range []string{"  ASSIGN inhouse/app#1 to house.me?", "[dry-run] PUT ", "/issues/1", "assignee_ids",
		"[dry-run] nothing was sent."} {
		if !strings.Contains(got, want) {
			t.Errorf("the modal's bytes lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "/rest/api/2/") {
		t.Fatalf("a GitLab assign was sent as Jira's:\n%s", got)
	}
}

// The path production takes: the TUI's a always passes an empty login, so
// "yourself" is the tracker's own answer to who the credential is, as antler
// issue assign --me asks it. On GitLab that is GET /api/v4/user, and the
// login it names is the one resolved to an id and sent.
func TestTheTUIsAssignToYourselfAsksGitLabWhoYouAre(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	var asked string
	env, srv, _ := multiorgEnvWith(t, "", map[string]http.HandlerFunc{
		"gitlab.inhouse.example GET /api/v4/user": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"id":5,"username":"house.self"}`))
		},
		"gitlab.inhouse.example GET /api/v4/users": func(w http.ResponseWriter, r *http.Request) {
			asked = r.URL.Query().Get("username")
			_, _ = w.Write([]byte(`[{"id":5,"username":"house.self"}]`))
		},
	})
	w, buf, err := env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Assign(context.Background(), "inhouse/app#1", ""); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	if !strings.Contains(strings.Join(srv.paths, "\n"), "GET /api/v4/user\n") {
		t.Errorf("the assign never asked GitLab who the credential is: %v", srv.paths)
	}
	if asked != "house.self" {
		t.Errorf("the login resolved to an id was %q, want house.self", asked)
	}
	got := buf.String()
	for _, want := range []string{"  ASSIGN inhouse/app#1 to house.self?", `"assignee_ids": [5]`} {
		if !strings.Contains(got, want) {
			t.Errorf("the modal's bytes lack %q:\n%s", want, got)
		}
	}
}

// On Jira Data Center "yourself" is /myself's name, and the modal's bytes are
// pinned whole: they are what the TUI showed before the assign went through
// the tracker's writer, and a moved byte here is a moved modal.
func TestTheTUIsAssignToYourselfOnJiraDataCenterShowsTheSameModal(t *testing.T) {
	h := newTUIWriterHarnessWith(t, `{"name":"a.self","accountId":""}`, "")
	w, buf, err := h.env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Assign(context.Background(), "OTHER-1", ""); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	want := "\n  ASSIGN OTHER-1 to a.self?\n" +
		"  --dry-run given; no confirmation needed, nothing will be sent.\n" +
		"\n" +
		"  [dry-run] PUT https://" + h.host + "/rest/api/2/issue/OTHER-1/assignee\n" +
		"  [dry-run] body: {\"name\": \"a.self\"}\n" +
		"  [dry-run] nothing was sent.\n"
	if got := buf.String(); got != want {
		t.Fatalf("the Data Center assign modal moved:\n got %q\nwant %q", got, want)
	}
}

// On Jira Cloud there is no username: /myself names an accountId alone, and
// the assign sends it under accountId, as antler issue assign --me does. The
// TUI used to send {"name": ""} there.
func TestTheTUIsAssignToYourselfOnJiraCloudSendsTheAccountID(t *testing.T) {
	h := newTUIWriterHarnessWith(t, `{"accountId":"acc-5"}`, "jira-cloud")
	w, buf, err := h.env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Assign(context.Background(), "OTHER-1", ""); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	got := buf.String()
	if !strings.Contains(got, `[dry-run] body: {"accountId": "acc-5"}`) {
		t.Errorf("a Cloud assign did not name the account id:\n%s", got)
	}
	if strings.Contains(got, `"name"`) {
		t.Errorf("a Cloud assign sent a username Cloud does not have:\n%s", got)
	}
}

// The TUI's confirmation reads the gate's own preview -- the request lines,
// the host they go to -- and does not show the gate's bookkeeping (its note
// for a --dry-run nobody here passed, the summary newTUICodeWriter confirms
// with) as if it were something said about the write. That wording lives in
// internal/write and in this package, out of internal/tui's reach, so the
// reading is graded here, against the real output, from the side of the
// import that works.
func TestTheModalReadsTheTUIGatesOwnPreview(t *testing.T) {
	h := newTUIWriterHarness(t)
	w, buf, err := h.env.newTUICodeWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Review(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "932", "approved"); err != nil {
		t.Fatal(err)
	}
	p := tui.ReadPreview(buf.String())
	if !p.NothingSent {
		t.Errorf("the gate's closing line was not read:\n%s", buf)
	}
	if p.Host != h.host {
		t.Errorf("host = %q, want the request's %q", p.Host, h.host)
	}
	if len(p.Request) < 2 || !strings.HasPrefix(p.Request[0], "[dry-run] PUT https://"+h.host+"/") ||
		!strings.HasPrefix(p.Request[1], "[dry-run] body: ") {
		t.Errorf("request = %q, want the gate's method, URL and body lines", p.Request)
	}
	if len(p.Said) != 0 {
		t.Errorf("the gate's bookkeeping was read as said: %q", p.Said)
	}

	iw, ibuf, err := h.env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := iw.Assign(context.Background(), "OTHER-1", "a.dev"); err != nil {
		t.Fatal(err)
	}
	ip := tui.ReadPreview(ibuf.String())
	if len(ip.Said) != 1 || strings.TrimSpace(ip.Said[0]) != "ASSIGN OTHER-1 to a.dev?" {
		t.Errorf("said = %q, want the assign's own summary alone", ip.Said)
	}
}

// The TUI asks the code writer it is handed for the adapter's notes through
// forge.WriteNoter, by type assertion -- the seam `antler pr approve` prints
// them from. So the writer newTUICodeWriter hands over must still answer it:
// one wrapped in something that did not would lose Bitbucket's "addressed by
// the login" warning with nothing on screen to say a verdict went out under a
// guessed slug. Driven to the fallback for real: a login neither the pull
// request nor the user directory lists.
func TestTheTUIsCodeWriterHandsOverTheAdaptersNotes(t *testing.T) {
	h := newTUIWriterHarness(t)
	h.login, h.users = "nobody.here", `{"values":[],"isLastPage":true}`
	w, _, err := h.env.newTUICodeWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Review(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "932", "approved"); err != nil {
		t.Fatal(err)
	}
	n, ok := w.(forge.WriteNoter)
	if !ok {
		t.Fatalf("%T does not answer forge.WriteNoter; the TUI would never see a note", w)
	}
	notes := n.TakeWriteNotes()
	if len(notes) != 1 || !strings.Contains(notes[0], `no user slug for "nobody.here"`) {
		t.Fatalf("notes = %q, want the slug fallback's", notes)
	}
}
