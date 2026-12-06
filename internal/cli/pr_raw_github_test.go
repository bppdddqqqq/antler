package cli

import (
	"encoding/json"
	"net/http"
	"testing"
)

// #251: `pr --json-raw` refused on a GitHub source ("reads the code role only
// from a Bitbucket source"), which closed the escape hatch to fields the model
// does not carry -- mergeable_state, which is what explains a false mergeable.
// It now hands back GitHub's own payload, from the one read the adapter made.
func TestPRJSONRawOnGitHubIsGitHubsOwnPayload(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", map[string]http.HandlerFunc{
		"GET /repos/o/r/pulls/5": serve([]byte(`{"number":5,"state":"open","title":"t",
		  "mergeable":false,"mergeable_state":"dirty","head":{"ref":"x"},"base":{"ref":"main"}}`)),
	})
	if err := h.run(t, prRegistration(), "pr", "5", "--json-raw"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var got map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %s", h.stdout.String())
	}
	if got["mergeable_state"] != "dirty" {
		t.Errorf("got %v, want the server's own mergeable_state", got)
	}
	if len(h.requests) != 1 {
		t.Errorf("made %d requests, want the one read", len(h.requests))
	}
}
