package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// The seam's whole promise: a directory recorded under Options.Record is one
// Options.Replay answers from, with the server gone. It used to record
// nothing at all while CLAUDE.md said it recorded (found 2026-09-25).
func TestARecordingIsWhatReplayServesBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-AUSERNAME", "a.fixture")
		w.Header().Set("X-Total", "2")
		w.Header().Set("Set-Cookie", "session=SECRETSESSION")
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"issues":[{"key":"PROJ-1"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"values":[{"id":7}]}`))
	}))
	dir := t.TempDir()
	c := newTestClientWith(t, srv, Options{Record: dir})
	ctx := context.Background()

	var got struct{ Values []struct{ ID int } }
	if _, _, err := c.JSONRaw(ctx, "/rest/api/1.0/projects", url.Values{"limit": {"1"}}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Values) != 1 || got.Values[0].ID != 7 {
		t.Fatalf("the caller got %+v; recording must hand the body on unchanged", got)
	}
	var post map[string]any
	if _, err := c.PostJSON(ctx, "/rest/api/2/search", map[string]any{"jql": "project = PROJ"}, &post); err != nil {
		t.Fatal(err)
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 2 {
		t.Fatalf("recorded %v, want one file per read", files)
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		if strings.Contains(string(raw), "SECRETSESSION") {
			t.Errorf("%s carries the Set-Cookie; a session must never reach disk", f)
		}
		if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
			t.Errorf("%s is mode %v, want 0600: it holds real server content", f, st.Mode().Perm())
		}
	}

	// The server is gone; replay must answer both from what was recorded.
	srv.Close()
	c, err := New(config.Target{Name: "jira", Host: "unused.invalid"}, fakeStore{}, Options{Replay: dir})
	if err != nil {
		t.Fatal(err)
	}
	var again struct{ Values []struct{ ID int } }
	hdr, err := c.JSONWithHeaders(ctx, "/rest/api/1.0/projects", url.Values{"limit": {"1"}}, &again)
	if err != nil {
		t.Fatalf("replay could not serve the recording: %v", err)
	}
	if len(again.Values) != 1 || again.Values[0].ID != 7 || hdr.Get("X-AUSERNAME") != "a.fixture" || hdr.Get("X-Total") != "2" {
		t.Fatalf("replayed %+v with headers %v", again, hdr)
	}
	if _, err := c.PostJSON(ctx, "/rest/api/2/search", map[string]any{"jql": "project = PROJ"}, &post); err != nil {
		t.Fatalf("replay could not serve the recorded POST, so its key disagrees with replay's: %v", err)
	}
}

// Both seams at once would file what replay served as though a server had
// said it. CLAUDE.md promised this refusal; nothing made it.
func TestRecordAndReplayTogetherAreRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	var v any
	_, _, err := newTestClientWith(t, srv, Options{Replay: t.TempDir(), Record: t.TempDir()}).JSONRaw(context.Background(), "/x", nil, &v)
	if err == nil || !strings.Contains(err.Error(), "both set") {
		t.Fatalf("got %v, want a refusal naming both variables", err)
	}
}

// A body that is not JSON has no place in the replay format, so it is handed
// on and not recorded -- rather than recorded as something replay would then
// serve wrongly.
func TestANonJSONBodyIsPassedOnAndNotRecorded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("\x89PNG not json"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	dest := filepath.Join(t.TempDir(), "file.png")
	if _, err := newTestClientWith(t, srv, Options{Record: dir}).Stream(context.Background(), "/att", nil, dest, 1<<20); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "\x89PNG not json" {
		t.Fatalf("the download got %q", b)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("recorded %v for a body that is not JSON", files)
	}
}
