package bitbucketv1

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// TestARemovedAccountIsReportedInactiveRatherThanDropped pins the rule this
// task exists for: a removed Bitbucket account keeps its login but loses its
// mail address, and the server then rejects it as "not a user" with a 409
// that kills a whole pull-request create. Seeing it in `reviewers` is the
// point, so a dead account must never be silently dropped from the list.
//
// The brief's own version of this test hands both the reviewer-groups call
// and the per-login lookup the SAME single fixture body, shaped
// {"values":[{"user":{...}},...]} -- but neither of the Python implementation's own two
// calls (_reviewer_groups, whose items carry "name"/"users"; _user, which
// returns one bare user object) produces that envelope, so a body shaped
// like that can only ever decode to zero group members under the real
// route. Ruling 4 says Python wins where the two disagree, so this test
// asks multiHarness for the two distinct shapes the Python implementation's own two calls
// actually get back -- keeping the exact rule (found-but-dead is never
// dropped) the brief's test pins, on fixtures the real route can answer.
func TestARemovedAccountIsReportedInactiveRatherThanDropped(t *testing.T) {
	a, _ := multiHarness(t, map[string]string{
		"/settings/reviewer-groups": `{"values":[{"name":"g1","users":[
			{"name":"live.dev"},{"name":"gone.dev"}
		]}]}`,
		"/users/live.dev": `{"name":"live.dev","displayName":"Live","emailAddress":"l@example.invalid","active":true}`,
		"/users/gone.dev": `{"name":"gone.dev","displayName":"Gone","emailAddress":"","active":true}`,
	}, nil)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d users, want 2 -- a dead account is a warning, never a silent drop", len(us))
	}
	byName := map[string]forge.User{}
	for _, u := range us {
		byName[u.Name] = u
	}
	if !byName["live.dev"].Active {
		t.Errorf("live.dev = %+v, want Active", byName["live.dev"])
	}
	if byName["gone.dev"].Active {
		t.Error("an account with no mail address has been retired and must report inactive")
	}
	if byName["gone.dev"].DisplayName != "Gone" {
		t.Errorf("gone.dev DisplayName = %q, want %q -- a resolved-but-dead account still carries its record",
			byName["gone.dev"].DisplayName, "Gone")
	}
}

// A login the directory will not confirm at all (a 404, or the endpoint
// refusing) is not proof it is dead -- some accounts the pull-request API
// accepts are invisible to this lookup. It must still be reported, as a
// forge.User carrying only its Name: the CLI layer reads an empty
// DisplayName as "unknown" rather than "dead", distinguishing the two
// without a field this shared model has no room for.
func TestAnUnresolvableLoginIsReportedByNameAloneNotDropped(t *testing.T) {
	a, _ := multiHarness(t,
		map[string]string{
			"/settings/reviewer-groups": `{"values":[{"name":"g1","users":[{"name":"ghost.dev"}]}]}`,
		},
		map[string]bool{"/users/ghost.dev": true},
	)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 {
		t.Fatalf("got %d users, want 1", len(us))
	}
	if us[0].Name != "ghost.dev" {
		t.Errorf("Name = %q, want ghost.dev", us[0].Name)
	}
	if us[0].DisplayName != "" || us[0].Email != "" || us[0].Active {
		t.Errorf("unresolved user = %+v, want everything but Name at its zero value", us[0])
	}
}

// The reviewer-groups endpoint needs permissions not every caller has --
// the Python implementation's own _reviewer_groups swallows that into an empty result
// rather than failing the whole command, and this method does the same.
func TestReviewersSwallowsAReviewerGroupsFailureIntoAnEmptyNonNilSlice(t *testing.T) {
	a, _ := multiHarness(t, nil, map[string]bool{"/settings/reviewer-groups": true})
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if us == nil {
		t.Fatal("us is nil, want a non-nil empty slice")
	}
	if len(us) != 0 {
		t.Fatalf("us = %+v, want none", us)
	}
}

// Every unique member across every group is looked up exactly once, even
// when a login sits in more than one group -- matching the Python implementation's own
// `if n not in people` dedupe.
func TestReviewersDedupesAMemberSharedAcrossGroups(t *testing.T) {
	a, _ := multiHarness(t, map[string]string{
		"/settings/reviewer-groups": `{"values":[
			{"name":"g1","users":[{"name":"shared.dev"}]},
			{"name":"g2","users":[{"name":"shared.dev"}]}
		]}`,
		"/users/shared.dev": `{"name":"shared.dev","displayName":"Shared","emailAddress":"s@example.invalid","active":true}`,
	}, nil)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 {
		t.Fatalf("us = %+v, want exactly one entry for the shared login", us)
	}
}

func TestReviewersAsksTheSameRouteBitbucketReviewersGoUsed(t *testing.T) {
	a, asked := harness(t, `{"values":[]}`)
	if _, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), nil); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.HasSuffix((*asked)[0], "/repos/repo-one/settings/reviewer-groups") {
		t.Fatalf("asked for %v, want a request to .../settings/reviewer-groups", *asked)
	}
}

// A config-tagged login that belongs to NO reviewer group must still be
// resolved individually, exactly like a group member -- this is the whole
// reason extraLogins exists. Rendering it as "unknown" purely because it
// carries no group membership would turn a diagnostic (the directory
// cannot confirm this login) into a false alarm for a login the directory
// would in fact have resolved.
func TestAnExtraLoginOutsideEveryGroupIsStillIndividuallyResolved(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{
		"/settings/reviewer-groups": `{"values":[{"name":"g1","users":[{"name":"grouped.dev"}]}]}`,
		"/users/grouped.dev":        `{"name":"grouped.dev","displayName":"Grouped","emailAddress":"g@example.invalid","active":true}`,
		"/users/tagged.dev":         `{"name":"tagged.dev","displayName":"Tagged","emailAddress":"t@example.invalid","active":true}`,
	}, nil)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), []string{"tagged.dev"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]forge.User{}
	for _, u := range us {
		byName[u.Name] = u
	}
	tagged, ok := byName["tagged.dev"]
	if !ok {
		t.Fatalf("us = %+v, want tagged.dev present", us)
	}
	if !tagged.Active || tagged.DisplayName != "Tagged" {
		t.Errorf("tagged.dev = %+v, want it individually resolved (Active, DisplayName=Tagged), not left as an unresolved placeholder", tagged)
	}
	found := false
	for _, p := range *asked {
		if strings.HasSuffix(p, "/users/tagged.dev") {
			found = true
		}
	}
	if !found {
		t.Fatalf("asked %v, want a lookup for /users/tagged.dev", *asked)
	}
}

// The same login named twice (once by a group, once by config) is resolved
// once, not twice.
func TestAnExtraLoginAlreadyInAGroupIsNotResolvedTwice(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{
		"/settings/reviewer-groups": `{"values":[{"name":"g1","users":[{"name":"both.dev"}]}]}`,
		"/users/both.dev":           `{"name":"both.dev","displayName":"Both","emailAddress":"b@example.invalid","active":true}`,
	}, nil)
	us, err := a.Reviewers(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), []string{"both.dev"})
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 {
		t.Fatalf("us = %+v, want exactly one entry", us)
	}
	if len(*asked) != 2 { // one reviewer-groups fetch, one /users/both.dev lookup
		t.Errorf("asked %v, want 2 requests (groups + a single lookup, not a repeat)", *asked)
	}
}
