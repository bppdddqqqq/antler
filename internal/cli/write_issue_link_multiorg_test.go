package cli

import (
	"strings"
	"testing"
)

// Ruling 10: no tracker stores a link to another server's issue, so a link
// whose two keys route to two organisations is refused before any request.
func TestLinkingIssuesOnTwoSourcesIsRefusedBeforeAnyRequest(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	_, stderr, code := runAntler(t, "issue", "link", "inhouse-gitlab:#1", "public-github:#2", "--yes")
	if code != 1 || !strings.Contains(stderr, "issue link joins two issues on one tracker: inhouse-gitlab:#1 is organisation inhouse's, public-github:#2 is public's; "+
		"no tracker stores a link to another server's issue -- mention it in a comment instead") {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
	// A ref to another organisation beside a bare key is the same refusal:
	// the bare key never leaves the primary.
	_, stderr, code = runAntler(t, "issue", "link", "inhouse/app#1", "public-github:#2", "--yes")
	if code != 1 || !strings.Contains(stderr, "no tracker stores a link to another server's issue") {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
}

// Two keys on one tracker link as today: two refs naming one source, and two
// bare keys in a run with one organisation.
func TestLinkingTwoIssuesOnOneSourceRoutesThere(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := issueLinkRegistration().spec
	got, args, err := e.route(spec, flagLookup{}, []string{"public-github:#1", "public-github:#2"})
	if err != nil || got.Cfg.Resolution.Org != "public" || args[0] != "#1" || args[1] != "#2" {
		t.Fatalf("got %v %v %v", got, args, err)
	}
}

func TestLinkingTwoBareKeysWithOneOrganisationIsUntouched(t *testing.T) {
	e := envHere(t)
	spec := issueLinkRegistration().spec
	got, args, err := e.route(spec, flagLookup{}, []string{"HOUSE-1", "HOUSE-2"})
	if err != nil || got != e || args[0] != "HOUSE-1" || args[1] != "HOUSE-2" {
		t.Fatalf("got %v %v %v", got != e, args, err)
	}
	// --types takes no key, and lists the acting organisation's types.
	if got, args, err := e.route(spec, flagLookup{}, nil); err != nil || got != e || len(args) != 0 {
		t.Fatalf("got %v %v %v", got != e, args, err)
	}
}
