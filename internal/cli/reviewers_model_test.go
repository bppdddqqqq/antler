package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// reviewersGroupsPayload answers both callers that ask for it: runReviewers'
// own env.reviewerGroups (for the --json Groups map and the text listing)
// and the forge adapter's Reviewers (for the set of logins to resolve) --
// see bitbucket_reviewers.go's reviewerGroups doc comment for why the same
// route is asked twice rather than once. Core's two members are listed in a
// specific order deliberately: ghost.dev's own lookup 404s below, so this
// payload is also what exercises reviewerStateWord's three branches in one
// command run rather than three separate fixtures.
const reviewersGroupsPayload = `{"values":[
  {"name":"Core","users":[{"name":"a.dev"},{"name":"ghost.dev"}]},
  {"name":"QA","users":[{"name":"b.dev"}]}
]}`

// reviewersServer resolves a.dev live, b.dev found-but-inactive, and 404s
// ghost.dev -- the three states reviewerStateWord distinguishes: found and
// active ("live"), found and not ("dead"), and the directory refusing to
// confirm the login at all ("unknown", read off an empty DisplayName rather
// than an error, since a 404 here is not proof of anything -- see
// resolveUser's own doc comment in pkg/forge/bitbucket/repo.go).
func reviewersServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-AUSERNAME", "pat.sample")
	switch {
	case strings.HasSuffix(r.URL.Path, "/settings/reviewer-groups"):
		_, _ = w.Write([]byte(reviewersGroupsPayload))
	case strings.HasSuffix(r.URL.Path, "/users/a.dev"):
		_, _ = w.Write([]byte(`{"name":"a.dev","displayName":"A Dev","emailAddress":"a@example.invalid","active":true}`))
	case strings.HasSuffix(r.URL.Path, "/users/b.dev"):
		_, _ = w.Write([]byte(`{"name":"b.dev","displayName":"B Dev","emailAddress":"b@example.invalid","active":false}`))
	default:
		// ghost.dev, and anything else this test did not expect: the
		// directory has no record, exactly what a real 404 looks like.
		w.WriteHeader(http.StatusNotFound)
	}
}

// TestRunReviewersJSONEmitsTheModel makes the `reviewers json` retired
// parity case's retiredWhy true: it claimed replacement coverage by
// "internal/cli tests covering runReviewers" that did not exist. This is
// that test -- it also exercises reviewerStateWord's DisplayName == ""
// heuristic and the per-group Members ordering, both previously graded by
// nothing (see this task's report for the fix-round history).
func TestRunReviewersJSONEmitsTheModel(t *testing.T) {
	h := newModelHarness(t, reviewersServer)
	out := h.run(t, reviewersRegistration(), "reviewers", "--json")

	var d reviewersDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("--json output did not decode as reviewersDoc: %v\n%s", err, out)
	}

	byName := map[string]reviewerJSON{}
	for _, u := range d.Users {
		byName[u.Name] = u
	}
	if len(byName) != 3 {
		t.Fatalf("Users = %d entries, want 3 (a.dev, b.dev, ghost.dev); got %+v", len(byName), d.Users)
	}

	if got := byName["a.dev"].State; got != "live" {
		t.Errorf("a.dev State = %q, want %q", got, "live")
	}
	if got := byName["b.dev"].State; got != "dead" {
		t.Errorf("b.dev State = %q, want %q", got, "dead")
	}
	if got := byName["ghost.dev"].State; got != "unknown" {
		t.Errorf("ghost.dev State = %q, want %q", got, "unknown")
	}
	if byName["ghost.dev"].DisplayName != "" {
		t.Errorf("ghost.dev DisplayName = %q, want empty -- the unresolved marker reviewerStateWord reads", byName["ghost.dev"].DisplayName)
	}
	// A found-but-dead account keeps its record (rail: never silently
	// dropped, see reviewerStateWord's own comment) -- b.dev must still
	// carry the display name and mail the directory gave back even though
	// its state is "dead".
	if byName["b.dev"].DisplayName != "B Dev" {
		t.Errorf("b.dev DisplayName = %q, want %q", byName["b.dev"].DisplayName, "B Dev")
	}

	// The group-map ordering: each group's Members list must survive in the
	// server's own order (Core's own two members, in the order
	// reviewersGroupsPayload lists them), not be re-sorted or deduped away.
	if got := d.Groups["Core"]; len(got) != 2 || got[0] != "a.dev" || got[1] != "ghost.dev" {
		t.Errorf("Groups[\"Core\"] = %v, want [a.dev ghost.dev] in that order", got)
	}
	if got := d.Groups["QA"]; len(got) != 1 || got[0] != "b.dev" {
		t.Errorf("Groups[\"QA\"] = %v, want [b.dev]", got)
	}
}
