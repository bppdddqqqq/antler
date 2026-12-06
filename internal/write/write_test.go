package write

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func gate(yes, dryRun, tty bool, answer string) (Gate, *bytes.Buffer) {
	var out bytes.Buffer
	return Gate{Yes: yes, DryRun: dryRun, StdinIsTTY: tty,
		Stdout: &out, Stdin: strings.NewReader(answer)}, &out
}

// approve mints the token a command mints, so a test that exercises Call goes
// through the same gate a user would rather than forging one.
func approve(t *testing.T, g Gate) Approval {
	t.Helper()
	a, err := Confirm(g, "  s")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Rail 9, and the reason it exists: a non-interactive caller is an agent, and
// letting one write to a host the whole team shares is the failure this stops.
func TestConfirmRefusesWithoutATerminal(t *testing.T) {
	g, out := gate(false, false, false, "")
	_, err := Confirm(g, "  about to merge PR #1")
	if !errors.Is(err, ErrNoConfirmation) {
		t.Fatalf("got %v, want ErrNoConfirmation", err)
	}
	if !strings.Contains(out.String(), "about to merge PR #1") {
		t.Fatal("the summary must still be printed")
	}
	if strings.Contains(out.String(), "Type 'yes'") {
		t.Fatal("it must not prompt when there is nobody to answer")
	}
}

func TestYesProceedsWithoutATerminal(t *testing.T) {
	g, out := gate(true, false, false, "")
	a, err := Confirm(g, "  s")
	if err != nil {
		t.Fatal(err)
	}
	if (a == Approval{}) {
		t.Fatal("--yes must mint an approval; the zero value is what Call refuses")
	}
	if strings.Contains(out.String(), "proceeding") {
		t.Fatalf("Confirm must not announce success before the request: %q", out.String())
	}
}

// --dry-run needs no confirmation because it sends nothing.
func TestDryRunNeedsNoConfirmation(t *testing.T) {
	g, out := gate(false, true, false, "")
	if _, err := Confirm(g, "  s"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no confirmation needed") {
		t.Fatalf("got %q", out.String())
	}
}

func TestATerminalIsAsked(t *testing.T) {
	for _, c := range []struct {
		answer  string
		wantErr bool
	}{{"yes\n", false}, {"y\n", false}, {"YES\n", false}, {"no\n", true}, {"\n", true}, {"", true}} {
		g, out := gate(false, false, true, c.answer)
		_, err := Confirm(g, "  s")
		if (err != nil) != c.wantErr {
			t.Errorf("answer %q gave %v", c.answer, err)
		}
		if !strings.Contains(out.String(), "Type 'yes' to continue:") {
			t.Errorf("answer %q: no prompt shown", c.answer)
		}
		if c.wantErr && !errors.Is(err, ErrAborted) {
			t.Errorf("answer %q: want ErrAborted, got %v", c.answer, err)
		}
	}
}

// Rail 10: --dry-run prints the exact request and sends nothing. The client is
// nil here on purpose -- reaching the network would panic.
func TestDryRunPrintsTheRequestAndSendsNothing(t *testing.T) {
	g, out := gate(false, true, false, "")
	body := map[string]any{"status": "APPROVED"}
	got, err := Call(context.Background(), nil, g, approve(t, g), "bb.example.invalid", "PUT",
		"/rest/api/1.0/x", url.Values{"a": {"1"}}, body)
	if err != nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
	s := out.String()
	for _, want := range []string{
		"[dry-run] PUT https://bb.example.invalid/rest/api/1.0/x?a=1",
		`[dry-run] body: {"status": "APPROVED"}`,
		"[dry-run] nothing was sent.",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
}

func TestDryRunWithNoBodySaysNone(t *testing.T) {
	g, out := gate(false, true, false, "")
	Call(context.Background(), nil, g, approve(t, g), "h", "POST", "/x", nil, nil)
	if !strings.Contains(out.String(), "[dry-run] body: (none)") {
		t.Fatalf("got %q", out.String())
	}
}

// The dry-run line is diffed against Python's, and json.dumps puts a space
// after every separator where Go puts none.
func TestBodySpacingMatchesJSONDumps(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"a":1,"b":2}`, `{"a": 1, "b": 2}`},
		{`{"a":[1,2],"b":{"c":3}}`, `{"a": [1, 2], "b": {"c": 3}}`},
		{`{"a":"x,y:z"}`, `{"a": "x,y:z"}`},
		{`{"a":"quote\":here"}`, `{"a": "quote\":here"}`},
	} {
		if got := pySeparators([]byte(c.in)); got != c.want {
			t.Errorf("pySeparators(%s) = %s, want %s", c.in, got, c.want)
		}
	}
}

// The fixture seams reproduce reads. A write must never pass itself off as one
// while a seam is set -- not even --dry-run, which does no I/O anyway.
func TestAWriteIsRefusedUnderTheFixtureSeams(t *testing.T) {
	for _, env := range []string{"ANTLER_HTTP_REPLAY", "ANTLER_HTTP_RECORD"} {
		t.Setenv(env, "/tmp/whatever")
		g, _ := gate(true, true, false, "")
		_, err := Call(context.Background(), nil, g, approve(t, g), "h", "POST", "/x", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "fixture seams cover reads only") {
			t.Errorf("%s: got %v", env, err)
		}
		t.Setenv(env, "")
	}
}

// The dry-run body line is diffed against the Python implementation's, and json.dumps writes a
// tag as a tag. Go's json.Marshal would print "<Foo>".
func TestTheDryRunBodyIsNotHTMLEscaped(t *testing.T) {
	g, out := gate(false, true, false, "")
	body := map[string]string{"text": "see <Foo> & <Bar>"}
	if _, err := Call(context.Background(), nil, g, approve(t, g), "example.test", "POST", "/x", nil, body); err != nil {
		t.Fatal(err)
	}
	want := `[dry-run] body: {"text": "see <Foo> & <Bar>"}`
	if !strings.Contains(out.String(), want) {
		t.Fatalf("got %q, want it to contain %q", out.String(), want)
	}
}

// An upload's dry run names each file and its size, and never prints the
// bytes: an attachment is usually a log or a dump, and --dry-run exists to
// show the request, not to page a binary into the terminal. The header the
// server demands is shown too, because it is part of the request.
func TestTheDryRunOfAnUploadNamesTheFilesAndNotTheirBytes(t *testing.T) {
	g, out := gate(false, true, false, "")
	body := transport.Multipart{
		Field:  "file",
		Files:  []transport.File{{Name: "tm.log", Content: []byte("SECRET-LOOKING-BYTES")}, {Name: "b.zip", Content: []byte{0, 1, 2}}},
		Header: map[string]string{"X-Atlassian-Token": "no-check"},
	}
	if _, err := Call(context.Background(), nil, g, approve(t, g), "example.test", "POST", "/x", nil, body); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{
		"  [dry-run] POST https://example.test/x\n",
		"  [dry-run] header: X-Atlassian-Token: no-check\n",
		"  [dry-run] body: multipart/form-data: file=tm.log (20 bytes), file=b.zip (3 bytes)\n",
		"  [dry-run] nothing was sent.\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "SECRET-LOOKING-BYTES") {
		t.Fatalf("the dry run printed a file's content:\n%s", s)
	}
}

// newTestClient aims a real transport.Client at a local server. internal/write
// cannot reach pkg/transport's own test helper -- it is in that package's test
// binary -- so the client is built the way production builds one and pointed
// somewhere harmless.
func newTestClient(t *testing.T, srv *httptest.Server) *transport.Client {
	t.Helper()
	c, err := transport.New(config.Target{
		Name: "x", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "svc", Kind: "jira",
	}, secret.Credentials(secret.Fake{"svc": "NOTAREALTOKEN"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return c
}

// C4, at the gate: a write answered 503 is sent once and reported as one that
// may have landed. Nothing between Confirm and the wire may turn it into a
// second attempt, and the sent line must not print, because the write did not
// succeed -- it may or may not have happened.
func TestCallSendsAWriteAnsweredByAGatewayErrorOnce(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	var out bytes.Buffer
	g := Gate{Yes: true, Stdout: &out}
	a, err := Confirm(g, "  DO THING?")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Call(context.Background(), newTestClient(t, srv), g, a, "example.invalid", "POST", "/x", nil, map[string]string{"a": "b"})
	if !errors.Is(err, transport.ErrMayHaveLanded) {
		t.Fatalf("got %v, want ErrMayHaveLanded", err)
	}
	if got := n.Load(); got != 1 {
		t.Fatalf("the write reached the server %d times, want 1", got)
	}
	if strings.Contains(out.String(), "sent.") {
		t.Fatalf("a write that may not have landed printed the sent line:\n%s", out.String())
	}
}

// #88: a write that skipped Confirm must not send. The zero Approval is what a
// forgotten call would pass, and it is refused rather than trusted -- which is
// what turns the funnel from call-site discipline into something the compiler
// and this test hold up.
func TestCallRefusesTheZeroApproval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a request was sent without confirmation")
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	g := Gate{Yes: true, Stdout: io.Discard}
	_, err := Call(context.Background(), c, g, Approval{}, "example.invalid", "POST", "/x", nil, nil)
	if !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("got %v, want ErrUnconfirmed", err)
	}
}

// The success line comes after the response, so a tail that sees it knows the
// request landed rather than that it was about to be attempted.
func TestTheSentLinePrintsAfterTheResponse(t *testing.T) {
	var out bytes.Buffer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s := out.String(); strings.Contains(s, "sent") {
			t.Errorf("the success line printed before the request reached the server:\n%s", s)
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	g := Gate{Yes: true, Stdout: &out}
	a, err := Confirm(g, "  DO THING?")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "proceeding") || strings.Contains(out.String(), "sent") {
		t.Fatalf("a success-looking line printed before the request:\n%s", out.String())
	}
	if _, err := Call(context.Background(), c, g, a, "example.invalid", "POST", "/x", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  --yes given; sent.") {
		t.Fatalf("no sent line after the response:\n%s", out.String())
	}
}

// Without --yes there was nothing to say before, and there is nothing to say
// after: a user who typed the word watched it happen.
func TestATypedYesGetsNoSentLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	g, out := gate(false, false, true, "yes\n")
	a, err := Confirm(g, "  s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Call(context.Background(), c, g, a, "example.invalid", "POST", "/x", nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "sent.") {
		t.Fatalf("got %q", out.String())
	}
}

// Local is the funnel for a write to this machine's own disk: the same
// token, refused when it is the zero value.
func TestLocalRefusesTheZeroApproval(t *testing.T) {
	g, _ := gate(true, false, false, "")
	called := false
	err := Local(Approval{}, g, func() error { called = true; return nil })
	if !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("got %v, want ErrUnconfirmed", err)
	}
	if called {
		t.Fatal("the write ran without an approval")
	}
}

func TestLocalDoesNothingUnderDryRun(t *testing.T) {
	g, out := gate(false, true, false, "")
	a := approve(t, g)
	called := false
	if err := Local(a, g, func() error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("--dry-run ran the write")
	}
	if !strings.Contains(out.String(), "  [dry-run] nothing was changed.\n") {
		t.Fatalf("got %q", out.String())
	}
}

// The line is a report of an outcome, so a failed write must not print it --
// the same reason Call says "sent." only after the response.
func TestLocalSaysDoneOnlyAfterSuccessUnderYes(t *testing.T) {
	g, out := gate(true, false, false, "")
	a := approve(t, g)
	boom := errors.New("boom")
	if err := Local(a, g, func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("got %v, want the write's own error", err)
	}
	if strings.Contains(out.String(), "done.") {
		t.Fatalf("a failed write said done: %q", out.String())
	}
	if err := Local(a, g, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "  --yes given; done.\n") {
		t.Fatalf("got %q", out.String())
	}
}

// Ruling 13: a write that reaches an organisation other than the project's
// primary names it on the line after the summary, on every path that can go
// on to send -- --dry-run and --yes alike, not only the prompted one, because
// an agent passing --yes is exactly who must leave the line behind.
func TestATargetLineFollowsTheSummaryOnEveryPath(t *testing.T) {
	for _, g := range []Gate{{DryRun: true}, {Yes: true}, {StdinIsTTY: true, Stdin: strings.NewReader("yes\n")}} {
		var out bytes.Buffer
		g.Stdout, g.Target = &out, "  target: organisation public (source public-github at api.github.public.example), not project mainline's primary inhouse"
		if _, err := Confirm(g, "Comment on #42"); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), "\nComment on #42\n  target: organisation public") {
			t.Fatalf("got %q", out.String())
		}
	}
}

// Every setup with one organisation leaves Target empty, and its bytes must
// not move by so much as a blank line.
func TestNoTargetLeavesConfirmByteIdentical(t *testing.T) {
	var out bytes.Buffer
	_, _ = Confirm(Gate{DryRun: true, Stdout: &out}, "S")
	if out.String() != "\nS\n  --dry-run given; no confirmation needed, nothing will be sent.\n" {
		t.Fatalf("got %q", out.String())
	}
}
