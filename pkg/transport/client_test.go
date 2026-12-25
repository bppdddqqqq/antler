package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// fakeToken is deliberately not a word. The leak test below greps the error
// message for it, and a short value like "tok" is a substring of "token" --
// the test then fails on the prose rather than on a real leak, and passes only
// once someone reworded the message.
const fakeToken = "NOTAREALTOKEN-4f2c9a"

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	return newTestClientWith(t, srv, Options{})
}

func newTestClientWith(t *testing.T, srv *httptest.Server, o Options) *Client {
	t.Helper()
	host := strings.TrimPrefix(srv.URL, "http://")
	c, err := New(config.Target{Name: "jira", Host: host, CredentialKey: "svc", Kind: "jira"},
		fakeStore{"svc": fakeToken}, o)
	if err != nil {
		t.Fatal(err)
	}
	c.scheme = "http"
	// newHTTPClient's CheckRedirect is the thing under test in the redirect
	// cases below, so it must survive here rather than being replaced by
	// srv.Client() wholesale -- only the transport (which trusts the test
	// server's TLS config) is taken from it.
	c.http = newHTTPClient(host, nil)
	c.http.Transport = srv.Client().Transport
	return c
}

func TestBearerTokenIsAttached(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != "Bearer "+fakeToken {
		t.Fatalf("Authorization = %q, want Bearer %s", got, fakeToken)
	}
}

func TestUnauthorizedSaysThePatIsInvalid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if !errors.Is(err, ErrBadToken) {
		t.Fatalf("got %v, want ErrBadToken", err)
	}
}

func TestConnectionFailureAsksAboutTheVpn(t *testing.T) {
	c, err := New(config.Target{Name: "jira", Host: "127.0.0.1:1", CredentialKey: "svc"}, fakeStore{"svc": fakeToken}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.scheme = "http"
	_, err = c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v, want ErrUnreachable", err)
	}
	if !strings.Contains(err.Error(), "VPN") {
		t.Fatalf("the message must mention the VPN, got %q", err)
	}
}

// droppingServer reads each request whole and then closes the connection
// without a word: the shape of a write that reached the server and whose
// answer was lost.
func droppingServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A write whose answer was lost may have landed, and sending it again could
// post it twice, which antler cannot undo (#219). So it must not read as a dead
// VPN -- nor wrap ErrUnreachable, which exits 3 and is what a script's retry
// would key on.
func TestALostWriteSaysItMayHaveLanded(t *testing.T) {
	c := newTestClient(t, droppingServer(t))
	_, err := c.Send(context.Background(), "POST", "/comment", nil, map[string]string{"text": "hi"})
	if !errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want ErrMayHaveLanded", err)
	}
	if errors.Is(err, ErrUnreachable) {
		t.Fatalf("a write that reached the server reads as unreachable: %v", err)
	}
	if !strings.Contains(err.Error(), "check it before sending it again") || strings.Contains(err.Error(), "VPN") {
		t.Fatalf("the message must say to check before resending, not blame the VPN: %q", err)
	}
}

// C4: a 502, 503 or 504 is usually a proxy answering for the server, and the
// server behind it may already have acted on the write -- a 504 is the proxy
// giving up on an answer the server may still be writing. Reported as a bare
// status, it read as "refused" and invited the second copy #219 is about.
func TestAWriteAnsweredByAGatewayErrorMayHaveLanded(t *testing.T) {
	resetLimitersForTest()
	captureWaits(t)
	for _, code := range []int{502, 503, 504} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				io.Copy(io.Discard, r.Body)
				// A 503 commonly asks to come back later; that is a
				// read's invitation, never a write's.
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(code)
				w.Write([]byte("upstream went away"))
			}))
			defer srv.Close()
			_, err := newTestClient(t, srv).Send(context.Background(), "POST", "/comment", nil, map[string]string{"text": "hi"})
			if got := n.Load(); got != 1 {
				t.Fatalf("the write was sent %d times, want 1", got)
			}
			if !errors.Is(err, ErrMayHaveLanded) || errors.Is(err, ErrUnreachable) {
				t.Fatalf("got %v, want ErrMayHaveLanded alone", err)
			}
			if StatusOf(err) != code {
				t.Fatalf("StatusOf = %d, want %d -- the wrap lost the status", StatusOf(err), code)
			}
			msg := err.Error()
			if !strings.Contains(msg, "HTTP "+strconv.Itoa(code)) || !strings.Contains(msg, "check it before sending it again") {
				t.Fatalf("the error must name the status and say to check before resending: %q", msg)
			}
		})
	}
}

// The same statuses on a read changed nothing, and keep today's words.
func TestAReadAnsweredByAGatewayErrorIsAPlainStatus(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	var out map[string]any
	err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out)
	if StatusOf(err) != http.StatusBadGateway || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want a plain 502", err)
	}
}

// A write that never connected sent nothing, so the VPN question is the right
// one and resending is safe.
func TestAWriteThatNeverConnectedAsksAboutTheVpn(t *testing.T) {
	c, err := New(config.Target{Name: "jira", Host: "127.0.0.1:1", CredentialKey: "svc"}, fakeStore{"svc": fakeToken}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.scheme = "http"
	_, err = c.Send(context.Background(), "POST", "/comment", nil, map[string]string{"text": "hi"})
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want ErrUnreachable alone", err)
	}
	if !strings.Contains(err.Error(), "VPN") {
		t.Fatalf("the message must mention the VPN, got %q", err)
	}
}

// A POST answered 303 has, by HTTP's own definition, been acted on: the
// redirect names where its result is. The next hop is never dialled -- a
// write's 303 is not followed -- and the refusal must still say it may have landed,
// rather than blame the dead host or say nothing was written.
func TestAWriteRedirectedToADeadHostSaysItMayHaveLanded(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
		}
		w.Header().Set("Location", "http://127.0.0.1:1/after")
		w.WriteHeader(http.StatusSeeOther)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Send(context.Background(), "POST", "/comment", nil, map[string]string{"text": "hi"})
	if posts.Load() != 1 {
		t.Fatalf("the server saw %d POSTs, want 1", posts.Load())
	}
	if !errors.Is(err, ErrMayHaveLanded) || errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v, want ErrMayHaveLanded alone -- the write landed", err)
	}
}

// A dial the client's own timeout cuts off sent nothing, and its error
// carries no *net.OpError -- the shape a VPN that drops packets produces.
func TestAWriteWhoseDialTimedOutAsksAboutTheVpn(t *testing.T) {
	// The client's own timeout is requestTimeout now, not http.Client.Timeout,
	// so that is what is shortened: setting the latter here would test a
	// limit production no longer has.
	shortWindows(t, 100*time.Millisecond, 100*time.Millisecond)
	c, err := New(config.Target{Name: "jira", Host: "192.0.2.1", CredentialKey: "svc"}, fakeStore{"svc": fakeToken}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.scheme = "http"
	c.http.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	_, err = c.Send(context.Background(), "POST", "/comment", nil, map[string]string{"text": "hi"})
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want ErrUnreachable alone -- nothing was sent", err)
	}
}

// A read that loses its answer changed nothing, so it keeps the plain text.
func TestALostReadStillAsksAboutTheVpn(t *testing.T) {
	c := newTestClient(t, droppingServer(t))
	_, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want ErrUnreachable alone", err)
	}
}

// Rail 1: an error must never carry the token.
func TestErrorsNeverContainTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("error leaked the token: %q", err)
	}
}

// A POST without Content-Type is accepted by Jira, which then ignores the body
// and answers as though the search were empty -- no error, no results. Replay
// cannot catch it, because replay sends nothing; this is the offline stand-in
// for the live half of the parity criterion that did.
func TestABodyIsSentWithItsContentType(t *testing.T) {
	var got string
	var seen []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Content-Type")
		seen, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var out map[string]any
	if _, err := c.PostJSON(context.Background(), "/x", map[string]any{"jql": "a"}, &out); err != nil {
		t.Fatal(err)
	}
	if got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if string(seen) != `{"jql":"a"}` {
		t.Fatalf("body = %s", seen)
	}
}

// A GET carries no body and must not claim one.
func TestAGetSendsNoContentType(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	var out map[string]any
	if err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("Content-Type = %q on a GET", got)
	}
}

// urllib raises for any 4xx or 5xx, so the Python side translates them all.
// Without this a 404 body decoded cleanly and the command carried on as though
// the issue existed -- `antler issue NOSUCH-1` printed an empty ticket.
func TestEveryErrorStatusIsTranslated(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   string
		is     error
	}{
		{404, `{"errorMessages":["gone"]}`, "404 not found: /rest/api/2/issue/X-1", ErrNotFound},
		{403, `{"errorMessages":["nope"]}`, "HTTP 403 from", nil},
		{500, `boom`, "HTTP 500 from", nil},
		{409, `conflict`, "HTTP 409 from", nil},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			w.Write([]byte(c.body))
		}))
		var out map[string]any
		err := newTestClient(t, srv).JSON(context.Background(), "/rest/api/2/issue/X-1", nil, &out)
		srv.Close()
		if err == nil {
			t.Errorf("status %d produced no error", c.status)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("status %d gave %q, want it to contain %q", c.status, err, c.want)
		}
		if c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("status %d is not the sentinel", c.status)
		}
	}
}

// A 2xx is not an error, and neither is a redirect the client already followed.
func TestASuccessIsNotTranslated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	var out map[string]any
	if err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatalf("201 became an error: %v", err)
	}
}

// The error body is clipped, as the Python side clips it.
func TestALongErrorBodyIsClipped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer srv.Close()
	var out map[string]any
	err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out)
	if err == nil {
		t.Fatal("no error")
	}
	if n := strings.Count(err.Error(), "x"); n > 400 {
		t.Fatalf("error carries %d body characters, want at most 400", n)
	}
}

// json.Marshal escapes <, > and & even when a MarshalJSON already produced the
// bytes, because it re-compacts with escaping on. Python's json.dumps does not,
// and --dry-run prints the body it is about to send -- so a comment carrying a
// tag would print one way here and another from the Python implementation. Send goes through
// MarshalNoEscape for the same reason.
func TestSendDoesNotHTMLEscapeTheBody(t *testing.T) {
	var seen []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	body := map[string]string{"text": "see <Foo> & <Bar>"}
	if _, err := newTestClient(t, srv).Send(context.Background(), "POST", "/x", nil, body); err != nil {
		t.Fatal(err)
	}
	if want := `{"text":"see <Foo> & <Bar>"}`; string(seen) != want {
		t.Fatalf("sent %s, want %s", seen, want)
	}
}

// TestDoPreservesAnAlreadyEscapedPath pins Do's path contract from its own
// doc comment: path arrives already percent-escaped, and Do must not escape
// it a second time. This is the shared-side pin the GitLab adapter's own
// nested-namespace test does not cover by itself -- a revert here would look
// like a GitLab-only regression when it actually breaks `antler reviewers` on any
// login with a space or accent, and `attachment-get`'s content-URL fallback on
// any filename with one.
func TestDoPreservesAnAlreadyEscapedPath(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{
			name: "a plain path with nothing to escape arrives unchanged",
			path: "/rest/api/1.0/projects/PROJ/repos/repo-one",
			want: "/rest/api/1.0/projects/PROJ/repos/repo-one",
		},
		{
			// bitbucket_reviewers.go's lookupUser builds exactly this shape.
			// Escaping it again here would turn %20 into %2520 and %C3%A9
			// into %25C3%25A9, which is the exact bug this test exists to
			// catch a return of.
			name: "a PathEscape'd segment with a space and a non-ASCII byte arrives singly-escaped",
			path: "/rest/api/1.0/users/" + url.PathEscape("John Doé"),
			want: "/rest/api/1.0/users/John%20Do%C3%A9",
		},
		{
			// The GitLab adapter's whole reason for existing: a "/" that must
			// stay a %2F, never be read back as a path separator.
			name: "an encoded slash inside one segment survives intact",
			path: "/api/v4/projects/" + url.PathEscape("group/subgroup/project"),
			want: "/api/v4/projects/group%2Fsubgroup%2Fproject",
		},
		{
			// A caller that (wrongly) hands Do a raw, unescaped "%" not
			// followed by two hex digits is not a case Do can preserve --
			// there is no valid escaped form to keep verbatim. PathUnescape
			// fails, EscapedPath() falls back to escaping the literal string,
			// and the request that arrives is still well-formed rather than
			// carrying a bare "%" a server would choke on.
			name: "a literal percent that is not a valid escape falls back to full escaping",
			path: "/secure/attachment/1/50% done.pdf",
			want: "/secure/attachment/1/50%25%20done.pdf",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.URL.EscapedPath()
			}))
			defer srv.Close()
			resp, err := newTestClient(t, srv).Do(context.Background(), "GET", tc.path, nil, nil, "application/json")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got != tc.want {
				t.Fatalf("arrived as %q, want %q", got, tc.want)
			}
		})
	}
}

// A redirect to another host must not carry the credential, whichever header
// it travels in. Go's own redirect logic strips Authorization and Cookie and
// nothing else, so the GitLab arm (PRIVATE-TOKEN) was forwarded verbatim.
func TestARedirectToAnotherHostDropsEveryAuthHeader(t *testing.T) {
	var seen http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/landed", http.StatusFound)
	}))
	defer first.Close()

	for _, kind := range []string{KindPrivateToken, KindBasic, ""} {
		t.Run("kind="+kind, func(t *testing.T) {
			c := newTestClient(t, first)
			c.credKind = kind
			c.account = "someone@example.invalid"
			resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			for _, h := range []string{"PRIVATE-TOKEN", "Authorization"} {
				if v := seen.Get(h); v != "" {
					t.Fatalf("%s reached the other host: %q", h, v)
				}
			}
		})
	}
}

// B3: Go re-sends a POST, PUT or DELETE answered 301, 302 or 303 as a GET
// with no body, and Send used to hand back that GET's answer with no error,
// so a write a proxy or a moved context path bounced read as done. Those
// three are refused instead, naming where they pointed, and nothing follows.
func TestSendRefusesARedirectedWrite(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		for _, code := range []int{301, 302, 303} {
			t.Run(fmt.Sprintf("%s answered %d", method, code), func(t *testing.T) {
				var followed atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/y" {
						followed.Add(1)
						w.Header().Set("Content-Type", "application/json")
						w.Write([]byte(`{"ok":true}`))
						return
					}
					io.Copy(io.Discard, r.Body)
					w.Header().Set("Location", "/y?session=SHOULD-NOT-PRINT")
					w.WriteHeader(code)
				}))
				defer srv.Close()
				var body any
				if method != "DELETE" {
					body = map[string]string{"text": "hi"}
				}
				raw, err := newTestClient(t, srv).Send(context.Background(), method, "/x", nil, body)
				if err == nil {
					t.Fatalf("a redirected %s reported success with %s", method, raw)
				}
				if n := followed.Load(); n != 0 {
					t.Fatalf("the redirect was followed: /y saw %d request(s)", n)
				}
				if !errors.Is(err, errWriteRedirected) {
					t.Fatalf("got %v, want errWriteRedirected", err)
				}
				if errors.Is(err, ErrUnreachable) {
					t.Fatalf("a redirected write reads as an unreachable host, which a script retries: %v", err)
				}
				msg := err.Error()
				if !strings.Contains(msg, srv.Listener.Addr().String()+"/y") {
					t.Fatalf("the error does not name where the redirect pointed: %q", msg)
				}
				if strings.Contains(msg, "SHOULD-NOT-PRINT") {
					t.Fatalf("the error printed the redirect's query: %q", msg)
				}
				if !strings.Contains(msg, strconv.Itoa(code)) {
					t.Fatalf("the error does not name the status: %q", msg)
				}
				if code == http.StatusSeeOther {
					// HTTP defines a 303 answering a POST as "done; the
					// result is over there", so saying nothing was written
					// would invite a second copy.
					if !errors.Is(err, ErrMayHaveLanded) || !strings.Contains(msg, "check it before sending it again") {
						t.Fatalf("a 303 must say the write may have landed: %q", msg)
					}
					return
				}
				if !strings.Contains(msg, "nothing was written") || errors.Is(err, ErrMayHaveLanded) {
					t.Fatalf("the error must say nothing was written: %q", msg)
				}
			})
		}
	}
}

// A 307 or 308 is not B3: it asks for the same method and body again at the
// new place, and Go re-sends both (the buffered body's GetBody). On the same
// host and scheme the credential goes with it, so it is followed -- GitHub
// answers a write to a renamed repository this way, and refusing it broke a
// write that would have worked.
func TestASameHostTemporaryRedirectOfAWriteIsFollowed(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		for _, code := range []int{307, 308} {
			t.Run(fmt.Sprintf("%s answered %d", method, code), func(t *testing.T) {
				var first atomic.Int32
				var gotMethod, gotBody, gotAuth string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, _ := io.ReadAll(r.Body)
					if r.URL.Path == "/x" {
						first.Add(1)
						w.Header().Set("Location", "/y")
						w.WriteHeader(code)
						return
					}
					gotMethod, gotBody, gotAuth = r.Method, string(b), r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{"ok":true}`))
				}))
				defer srv.Close()
				var body any
				want := ""
				if method != "DELETE" {
					body = map[string]string{"text": "hi"}
					want = `{"text":"hi"}`
				}
				raw, err := newTestClient(t, srv).Send(context.Background(), method, "/x", nil, body)
				if err != nil || string(raw) != `{"ok":true}` {
					t.Fatalf("raw=%s err=%v, want the target's answer", raw, err)
				}
				if gotMethod != method || gotBody != want {
					t.Fatalf("the target saw %s %q, want %s %q", gotMethod, gotBody, method, want)
				}
				if gotAuth != "Bearer "+fakeToken {
					t.Fatalf("the credential did not go with it: %q", gotAuth)
				}
				if n := first.Load(); n != 1 {
					t.Fatalf("the first place saw %d requests, want 1", n)
				}
			})
		}
	}
}

// A write sent to another host would arrive without its credential -- the
// redirect rule strips it there -- and come back as a 401 that reads like a
// bad token, or land somewhere nobody chose. It is refused, and the other host
// sees nothing.
func TestACrossHostTemporaryRedirectOfAWriteIsRefused(t *testing.T) {
	for _, code := range []int{307, 308} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var reached atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Add(1)
			}))
			defer other.Close()
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Location", other.URL+"/y")
				w.WriteHeader(code)
			}))
			defer first.Close()
			_, err := newTestClient(t, first).Send(context.Background(), "POST", "/x", nil, map[string]string{"text": "hi"})
			if n := reached.Load(); n != 0 {
				t.Fatalf("the other host saw %d request(s)", n)
			}
			if !errors.Is(err, errWriteRedirected) || errors.Is(err, ErrMayHaveLanded) {
				t.Fatalf("got %v, want errWriteRedirected alone", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, other.Listener.Addr().String()+"/y") || !strings.Contains(msg, "nothing was written") {
				t.Fatalf("the refusal must name the target and say nothing was written: %q", msg)
			}
		})
	}
}

// Nor over plain http: the credential would be stripped (B4), so the write
// would arrive without it, and in the clear.
func TestADowngradingTemporaryRedirectOfAWriteIsRefused(t *testing.T) {
	var reached atomic.Int32
	tr := oneNameTwoSchemes(t,
		func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Location", "http://example.com/landed")
			w.WriteHeader(http.StatusTemporaryRedirect)
		},
		func(w http.ResponseWriter, r *http.Request) { reached.Add(1) })
	c, err := New(config.Target{Name: "jira", Host: "example.com", CredentialKey: "svc", Kind: "jira"},
		fakeStore{"svc": fakeToken}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.http = newHTTPClient("example.com", nil)
	c.http.Transport = tr
	_, err = c.Send(context.Background(), "POST", "/x", nil, map[string]string{"text": "hi"})
	if n := reached.Load(); n != 0 {
		t.Fatalf("the plain-http hop saw %d request(s)", n)
	}
	if !errors.Is(err, errWriteRedirected) || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("got %v, want a refusal saying nothing was written", err)
	}
}

// A 307 whose body cannot be sent again is one Go itself declines to follow.
// Every body Send makes is buffered, so this is the policy's own guard,
// graded on the function: refused, and saying nothing was sent twice.
func TestATemporaryRedirectWhoseBodyCannotBeReplayedIsRefused(t *testing.T) {
	orig, _ := http.NewRequest("POST", "https://example.com/x", io.NopCloser(strings.NewReader(`{"a":1}`)))
	if orig.GetBody != nil {
		t.Fatal("the fixture's body is replayable; the test proves nothing")
	}
	next, _ := http.NewRequest("POST", "https://example.com/y", nil)
	next.Response = &http.Response{StatusCode: http.StatusTemporaryRedirect}
	err := newHTTPClient("example.com", nil).CheckRedirect(next, []*http.Request{orig})
	var rw *redirectedWrite
	if !errors.As(err, &rw) {
		t.Fatalf("got %v, want a refusal", err)
	}
	if msg := rw.refusal("example.com", true).Error(); !strings.Contains(msg, "nothing was sent twice") {
		t.Fatalf("the refusal must say nothing was sent twice: %q", msg)
	}
}

// Go hands a redirect back unfollowed when it names no Location, or when a
// 307's body cannot be sent again. A write answered that way used to read as
// done -- a 3xx is below 400 -- which is B3 by another road.
func TestAWriteAnsweredByARedirectGoDidNotFollowIsRefused(t *testing.T) {
	for _, code := range []int{302, 307} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(code)
			}))
			defer srv.Close()
			raw, err := newTestClient(t, srv).Send(context.Background(), "POST", "/x", nil, map[string]string{"text": "hi"})
			if !errors.Is(err, errWriteRedirected) || !strings.Contains(err.Error(), "nothing was written") {
				t.Fatalf("raw=%q err=%v, want a refusal saying nothing was written", raw, err)
			}
		})
	}
}

// A GET follows a same-host redirect. A read sent as a POST does not follow a
// 301/302/303 -- Jira's search, followed, became a GET with no body and
// answered with every issue in place of the query's -- and its refusal does
// not talk about a write, because there was none. A 307 keeps the search's
// body, so that one is followed.
func TestARedirectNeverTurnsASearchIntoAGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		case "/kept":
			http.Redirect(w, r, "/b", http.StatusTemporaryRedirect)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true,"method":"` + r.Method + `","body":` + strconv.Quote(string(b)) + `}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var out map[string]any
	if err := c.JSON(context.Background(), "/a", nil, &out); err != nil || out["ok"] != true {
		t.Fatalf("GET: out=%v err=%v", out, err)
	}
	out = nil
	_, err := c.PostJSON(context.Background(), "/a", map[string]any{"jql": "a"}, &out)
	if err == nil || out != nil {
		t.Fatalf("a redirected search was followed: out=%v err=%v", out, err)
	}
	if !errors.Is(err, errWriteRedirected) || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("got %v, want errWriteRedirected alone", err)
	}
	if strings.Contains(err.Error(), "written") || strings.Contains(err.Error(), "write") {
		t.Fatalf("a read's refusal talks about a write: %q", err)
	}
	out = nil
	if _, err := c.PostJSON(context.Background(), "/kept", map[string]any{"jql": "a"}, &out); err != nil {
		t.Fatalf("a 307'd search: %v", err)
	}
	if out["method"] != "POST" || out["body"] != `{"jql":"a"}` {
		t.Fatalf("the 307'd search arrived as %v %v", out["method"], out["body"])
	}
}

// oneNameTwoSchemes is a transport that sends https://example.com to one
// server and http://example.com to another: one host name, so a hop between
// them changes the scheme and nothing else. example.com is in httptest's
// certificate; the dialer, not DNS, decides where each port goes.
func oneNameTwoSchemes(t *testing.T, secureH, plainH http.HandlerFunc) *http.Transport {
	t.Helper()
	plain := httptest.NewServer(plainH)
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(secureH)
	t.Cleanup(secure.Close)
	tr := secure.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		switch addr {
		case "example.com:443":
			return d.DialContext(ctx, network, secure.Listener.Addr().String())
		case "example.com:80":
			return d.DialContext(ctx, network, plain.Listener.Addr().String())
		}
		return nil, fmt.Errorf("unexpected dial to %s", addr)
	}
	return tr
}

// B4: a same-host hop from https to http used to keep the credential, because
// only the host was compared. Over plain http the token is readable by anyone
// on the path, which is the thing the cross-host rule exists to prevent.
func TestRedirectToPlainHTTPDropsTheCredential(t *testing.T) {
	var seen http.Header
	tr := oneNameTwoSchemes(t,
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://example.com/landed", http.StatusFound)
		},
		func(w http.ResponseWriter, r *http.Request) {
			seen = r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{}`))
		})
	for _, kind := range []string{KindPrivateToken, KindBasic, ""} {
		t.Run("kind="+kind, func(t *testing.T) {
			seen = nil
			c, err := New(config.Target{Name: "jira", Host: "example.com", CredentialKey: "svc", Kind: "jira"},
				fakeStore{"svc": fakeToken}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			c.credKind = kind
			c.account = "someone@example.invalid"
			c.http = newHTTPClient("example.com", nil)
			c.http.Transport = tr
			resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if seen == nil {
				t.Fatal("the redirect never reached the plain-http server")
			}
			for _, h := range []string{"Authorization", "PRIVATE-TOKEN", "Cookie"} {
				if v := seen.Get(h); v != "" {
					t.Fatalf("%s crossed to plain http: %q", h, v)
				}
			}
		})
	}
}

// A same-host redirect keeps working: the header is re-sent, so a server that
// bounces /a to /b on itself still authenticates.
func TestASameHostRedirectKeepsTheCredential(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		}
		got = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	resp, err := newTestClient(t, srv).Do(context.Background(), "GET", "/a", nil, nil, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != "Bearer "+fakeToken {
		t.Fatalf("same-host redirect lost the credential: %q", got)
	}
}
