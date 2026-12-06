package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/version"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// emptyDir fails the test when dir holds anything at all, at any depth.
func emptyDir(t *testing.T, dir, why string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir {
			t.Errorf("%s: %s was created", why, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A library caller's environment does not steer the transport: the replay
// and record directories are what the caller passed, and an ANTLER_HTTP_*
// variable it never read neither serves a recording nor writes a server's
// responses to a directory the caller did not name.
func TestTheTransportReadsNoEnvironment(t *testing.T) {
	replay, rec := t.TempDir(), t.TempDir()
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	t.Setenv("ANTLER_HTTP_RECORD", rec)
	var served int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"name":"live"}`))
	}))
	defer srv.Close()
	c := newTestClientWith(t, srv, Options{})
	var out struct{ Name string }
	if err := c.JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatalf("the environment's replay and record reached the transport: %v", err)
	}
	if served != 1 || out.Name != "live" {
		t.Fatalf("served %d, body %+v; the request should have reached the server", served, out)
	}
	emptyDir(t, rec, "ANTLER_HTTP_RECORD was read")
}

// Options.Replay is the whole replay seam: it serves the recording, and the
// client it builds never asks the store for anything.
func TestOptionsReplayServesTheRecordingAndReadsNoCredential(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "GET_x_.json"),
		[]byte(`{"status":200,"headers":{},"body":{"name":"recorded"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := New(config.Target{Name: "jira", Host: "unused.invalid", CredentialKey: "svc"},
		fatalStore{t}, Options{Replay: dir})
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Name string }
	if err := c.JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "recorded" {
		t.Fatalf("body = %+v, want the recording", out)
	}
}

// fatalStore is a store no test may reach.
type fatalStore struct{ t *testing.T }

func (f fatalStore) Credential(key, origin string) (Credential, error) {
	f.t.Fatalf("the store was asked for %q at %s under replay", key, origin)
	return Credential{}, nil
}

// Both at once is refused where and how it was when both came from the
// environment: at the first request, in the CLI's own words, because those
// are the words its users set.
func TestBothReplayAndRecordAreRefusedAtTheFirstRequestInTodaysWords(t *testing.T) {
	c, err := New(config.Target{Name: "jira", Host: "unused.invalid"}, fakeStore{},
		Options{Replay: t.TempDir(), Record: t.TempDir()})
	if err != nil {
		t.Fatalf("New refused both; the refusal belongs to the first request: %v", err)
	}
	var out any
	err = c.JSON(context.Background(), "/x", nil, &out)
	const want = "ANTLER_HTTP_REPLAY and ANTLER_HTTP_RECORD are both set; replay serves recordings and record writes them, so set one"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestTheDefaultUserAgentIsTheCLIs(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, tc := range []struct{ set, want string }{
		{"", "antler-cli/" + version.String()},
		{"x/1", "x/1"},
	} {
		c := newTestClientWith(t, srv, Options{UserAgent: tc.set})
		var out any
		if err := c.JSON(context.Background(), "/x", nil, &out); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("Options{UserAgent: %q} sent User-Agent %q, want %q", tc.set, got, tc.want)
		}
	}
}

// The machine-wide bucket is a file only a caller that names its directory
// gets. Neither half may fall back to the cache directory the environment
// names: that is the CLI's to read, not the transport's.
func TestNoRateDirMeansNoSharedFile(t *testing.T) {
	cacheRoot := t.TempDir()
	t.Setenv("ANTLER_CACHE", cacheRoot)
	t.Setenv("XDG_CACHE_HOME", cacheRoot)
	resetLimitersForTest()
	paceLoopback = true
	t.Cleanup(func() { paceLoopback = false; resetLimitersForTest() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	get := func(c *Client) {
		t.Helper()
		for i := 0; i < 3; i++ {
			var out any
			if err := c.JSON(context.Background(), "/x", nil, &out); err != nil {
				t.Fatal(err)
			}
		}
	}

	none := newTestClientWith(t, srv, Options{})
	get(none)
	emptyDir(t, cacheRoot, "no RateDir, yet the environment's cache directory was used")
	// And not a relative file either: an empty directory joined to a host is
	// a path in whatever directory the process runs in.
	if l := limiterFor(none.Host(), 0, ""); l.shared {
		t.Fatal("a limiter created with no RateDir shares a file")
	}

	// The same host again, so its limiter is forgotten first: the client that
	// creates a host's limiter fixes its directory, and the first half's
	// empty one would otherwise stand.
	resetLimitersForTest()
	d := t.TempDir()
	c := newTestClientWith(t, srv, Options{RateDir: d})
	get(c)
	want := filepath.Join(d, strings.ReplaceAll(c.Host(), ":", "_")+".json")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("Options{RateDir} left no shared file at %s: %v", want, err)
	}
	emptyDir(t, cacheRoot, "a RateDir was given, yet the environment's cache directory was used")
}

// The client that creates a host's limiter fixes its directory, and a
// declared rate arriving later changes the rate on that same limiter -- it
// does not swap in one without the file. Otherwise a credential check's
// hand-built Target would quietly take the host off the machine's budget.
func TestADeclaredRateKeepsTheDirectoryItsCreatorGave(t *testing.T) {
	resetLimitersForTest()
	t.Cleanup(resetLimitersForTest)
	const host = "jira.example.invalid"
	d := t.TempDir()
	first := limiterFor(host, 0, d)
	later := limiterFor(host, 10, "")
	if later != first || later.rateDir != d || !later.shared {
		t.Fatalf("after a declared rate the host's limiter has rateDir %q, shared %v; want %q, true",
			later.rateDir, later.shared, d)
	}
	if limiterFor(host, 5, t.TempDir()).rateDir != d {
		t.Fatal("a second client's directory moved the host's shared file")
	}
}
