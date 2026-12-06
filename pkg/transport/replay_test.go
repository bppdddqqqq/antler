package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// The key format is the Python _replay_key(). The two implementations read the
// same checked-in fixture directory, so a disagreement here means the harness
// grades Go against a file Python never opened.
func TestReplayKeyMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/replay-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Query  map[string]any  `json:"query"`
		Body   json.RawMessage `json:"body"`
		Want   string          `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatalf("only %d key cases", len(cases))
	}
	for _, tc := range cases {
		var q url.Values
		if len(tc.Query) > 0 {
			q = url.Values{}
			for k, v := range tc.Query {
				q.Set(k, fmt.Sprintf("%v", v))
			}
		}
		var body []byte
		if len(tc.Body) > 0 && string(tc.Body) != "null" {
			body, err = canonicalJSON(tc.Body)
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := replayKey(tc.Method, tc.Path, q, body); got != tc.Want {
			t.Fatalf("replayKey(%s %s) = %q, want %q", tc.Method, tc.Path, got, tc.Want)
		}
	}
}

// A key must never be longer than a filesystem will take. macOS and Linux both
// stop at 255 bytes, and antler issue's field list alone pushed the plain form to
// 262 -- the command could not be recorded at all.
func TestALongQueryProducesAUsableFilename(t *testing.T) {
	q := url.Values{"fields": {strings.Repeat("customfield_10007,", 40)}}
	key := replayKey("GET", "/rest/api/2/issue/PROJ-1", q, nil)
	if len(key) > 255 {
		t.Fatalf("key is %d bytes: %q", len(key), key)
	}
	// Hashed, not truncated: two queries differing only past the cut must not
	// land on the same recording.
	other := url.Values{"fields": {strings.Repeat("customfield_10007,", 40) + "extra"}}
	if replayKey("GET", "/rest/api/2/issue/PROJ-1", other, nil) == key {
		t.Fatal("two different long queries share a key")
	}
}

func TestReplayServesTheRecordedBodyAndHeaders(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "GET_x_.json"), []byte(
		`{"status":200,"headers":{"X-AUSERNAME":"someone"},"body":{"name":"n"}}`), 0o600)

	// Rail: under replay no credential is read at all, so a store that has
	// nothing must still produce a working client -- Python never touches the
	// Keychain in replay mode either.
	c, err := New(config.Target{Name: "jira", Host: "unused.invalid", CredentialKey: "absent"}, fakeStore{}, Options{Replay: dir})
	if err != nil {
		t.Fatalf("replay must not need a credential: %v", err)
	}
	var out struct{ Name string }
	hdr, err := c.JSONWithHeaders(context.Background(), "/x", nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "n" {
		t.Fatalf("body = %+v", out)
	}
	if hdr.Get("X-AUSERNAME") != "someone" {
		t.Fatalf("headers = %v", hdr)
	}
}

// No fallback, no fuzzy match: a missing recording fails loudly naming the key
// it wanted, rather than answering with the wrong one.
func TestReplayNamesTheKeyItWanted(t *testing.T) {
	dir := t.TempDir()
	c, err := New(config.Target{Name: "jira", Host: "unused.invalid"}, fakeStore{}, Options{Replay: dir})
	if err != nil {
		t.Fatal(err)
	}
	var out any
	err = c.JSON(context.Background(), "/rest/api/2/myself", nil, &out)
	if err == nil {
		t.Fatal("a missing recording must be an error")
	}
	if want := "GET_rest_api_2_myself_.json"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error must name %q, got %v", want, err)
	}
}

// antler jql, antler issues and antler mine all POST to the same path with nothing in
// the query. Without the body in the key they are one recording, and replaying
// any of them answers with whichever was written last.
func TestTwoSearchesWithDifferentBodiesDoNotShareAKey(t *testing.T) {
	a, err := canonicalJSON([]byte(`{"jql":"project = PROJ","maxResults":5}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalJSON([]byte(`{"jql":"assignee = currentUser()","maxResults":5}`))
	if err != nil {
		t.Fatal(err)
	}
	ka := replayKey("POST", "/rest/api/2/search", nil, a)
	kb := replayKey("POST", "/rest/api/2/search", nil, b)
	if ka == kb {
		t.Fatalf("both searches key to %q", ka)
	}
	// Key order in the body must not change the key: the canonical form sorts.
	c, err := canonicalJSON([]byte(`{"maxResults":5,"jql":"project = PROJ"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := replayKey("POST", "/rest/api/2/search", nil, c); got != ka {
		t.Fatalf("reordering the body changed the key:\n %q\n %q", got, ka)
	}
}
